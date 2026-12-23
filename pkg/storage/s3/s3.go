package s3

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"slices"
	"strings"

	"github.com/enbu-net/enbu/pkg/storage"
	"github.com/minio/minio-go/v7"
	"github.com/minio/minio-go/v7/pkg/credentials"
	"github.com/opencontainers/go-digest"
)

type s3 struct {
	client *minio.Client
	bucket string
	prefix string
}

func (s3) PrefersParallelReads() bool { return true }

// NewS3 stores each revision as one object under prefix/revisions.
func New(client *minio.Client, bucket, prefix string) storage.Store {
	return s3{client, bucket, prefix}
}

// NewClient connects to an S3-compatible endpoint using environment, shared
// AWS profile, or IAM credentials. An empty endpoint selects Amazon S3.
func NewClient(endpoint, region string, pathStyle bool) (*minio.Client, error) {
	return newClient(endpoint, region, pathStyle, os.Getenv, &credentials.FileAWSCredentials{})
}

// newClient is NewClient with the environment getenv reads and the shared
// AWS files file reads.
func newClient(endpoint, region string, pathStyle bool, getenv func(string) string, file *credentials.FileAWSCredentials) (*minio.Client, error) {
	if endpoint == "" {
		endpoint = "https://s3.amazonaws.com"
	}
	u, err := url.Parse(endpoint)
	if err != nil {
		return nil, err
	}
	if (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.User != nil ||
		(u.Path != "" && u.Path != "/") || u.RawQuery != "" || u.Fragment != "" {
		return nil, fmt.Errorf("invalid S3 endpoint %q", endpoint)
	}
	region = cmp.Or(region, getenv("AWS_REGION"), getenv("AWS_DEFAULT_REGION"))
	lookup := minio.BucketLookupAuto
	if pathStyle {
		lookup = minio.BucketLookupPath
	}
	return minio.New(u.Host, &minio.Options{
		Secure:       u.Scheme == "https",
		Region:       region,
		BucketLookup: lookup,
		Creds:        credentials.NewChainCredentials([]credentials.Provider{envCredentials(getenv), file, &credentials.IAM{}}),
	})
}

// envCredentials are the AWS keys the environment names, as
// credentials.EnvAWS reads them; without both keys they are anonymous, and
// the chain asks the next provider.
func envCredentials(getenv func(string) string) *credentials.Static {
	id := cmp.Or(getenv("AWS_ACCESS_KEY_ID"), getenv("AWS_ACCESS_KEY"))
	secret := cmp.Or(getenv("AWS_SECRET_ACCESS_KEY"), getenv("AWS_SECRET_KEY"))
	signer := credentials.SignatureV4
	if id == "" || secret == "" {
		signer = credentials.SignatureAnonymous
	}
	return &credentials.Static{AccessKeyID: id, SecretAccessKey: secret, SessionToken: getenv("AWS_SESSION_TOKEN"), SignerType: signer}
}

func (s s3) base() string {
	p := strings.Trim(s.prefix, "/")
	if p == "" {
		return ""
	}
	return p + "/"
}

func (s s3) key(name string) string { return s.base() + "revisions/" + name }

// compareObject reads the already validated bytes back in one sequential GET.
// The expected length is already bounded, so a separate HEAD is unnecessary.
// Reading directly also avoids treating stale HEAD metadata as the GET's size.
// Never accept an early EOF or keep a second full frame.
func (s s3) compareObject(ctx context.Context, name string, expected []byte) error {
	core := minio.Core{Client: s.client}
	body, info, _, err := core.GetObject(ctx, s.bucket, s.key(name), minio.GetObjectOptions{})
	if err != nil {
		return s3Error(err)
	}
	defer func() { _ = body.Close() }()
	if info.Size >= 0 && info.Size != int64(len(expected)) {
		return storage.ErrCorrupt
	}
	// Compare the response without buffering another complete frame. A clean
	// EOF at the wrong size is corruption; an interrupted transport is an
	// I/O error, not evidence of a corrupt stored object.
	buf := make([]byte, min(len(expected), 32<<10))
	for start := 0; start < len(expected); {
		part := buf[:min(len(buf), len(expected)-start)]
		n, err := body.Read(part)
		if !bytes.Equal(part[:n], expected[start:start+n]) {
			return storage.ErrCorrupt
		}
		start += n
		if errors.Is(err, io.EOF) {
			if start != len(expected) {
				if info.Size >= 0 {
					return io.ErrUnexpectedEOF
				}
				return storage.ErrCorrupt
			}
			return nil
		}
		if err != nil {
			return s3Error(err)
		}
		if n == 0 {
			return io.ErrNoProgress
		}
	}
	var tail [1]byte
	if n, err := io.ReadFull(body, tail[:]); n != 0 {
		return storage.ErrCorrupt
	} else if !errors.Is(err, io.EOF) {
		return s3Error(err)
	}
	return nil
}

func (s s3) Publish(ctx context.Context, o storage.Object) error {
	if err := storage.ValidateObject(o); err != nil {
		return err
	}
	name, err := storage.Name(o.Kind, o.Rev)
	if err != nil {
		return err
	}
	data := o.Head
	opts := minio.PutObjectOptions{ContentType: "application/octet-stream", DisableMultipart: true}
	opts.SetMatchETagExcept("*")
	_, err = s.client.PutObject(ctx, s.bucket, s.key(name), bytes.NewReader(data), int64(len(data)), opts)
	if err != nil && !isExists(err) {
		return s3Error(err)
	}
	// Names are content-derived. A winning upload and an existing name must
	// both hold the exact bytes that ValidateObject checked above.
	if err := s.compareObject(ctx, name, data); err != nil {
		return fmt.Errorf("read back %s: %w", name, err)
	}
	return nil
}

func (s s3) FetchHead(ctx context.Context, kind storage.Kind, rev digest.Digest) ([]byte, error) {
	name, err := storage.Name(kind, rev)
	if err != nil {
		return nil, err
	}
	// Core exposes the metadata and stream of the same GET. No preliminary
	// HEAD/range request, and a stale HEAD cannot describe a different body.
	core := minio.Core{Client: s.client}
	body, info, _, err := core.GetObject(ctx, s.bucket, s.key(name), minio.GetObjectOptions{})
	if err != nil {
		return nil, s3Error(err)
	}
	defer func() { _ = body.Close() }()
	head, err := kind.ReadHeadStream(body, info.Size, rev)
	return head, s3Error(err)
}

func (s s3) Discover(ctx context.Context, kind storage.Kind) ([]digest.Digest, error) {
	prefix, err := storage.NamePrefix(kind)
	if err != nil {
		return nil, err
	}
	base := s.key("")
	var revs []digest.Digest
	var budget storage.ListingBudget
	listCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	// Iterate synchronously so stopping at the budget cannot prefetch another
	// page through the channel-based listing API.
	for entry := range s.client.ListObjectsIter(listCtx, s.bucket, minio.ListObjectsOptions{Prefix: base + prefix, Recursive: true}) {
		if entry.Err != nil {
			return nil, s3Error(entry.Err)
		}
		if err := budget.Add(entry.Key); err != nil {
			return nil, err
		}
		if rev, ok := storage.RevFromName(prefix, strings.TrimPrefix(entry.Key, base)); ok {
			revs, err = storage.AppendDiscoveryRef(revs, kind, rev)
			if err != nil {
				return nil, err
			}
		}
	}
	slices.Sort(revs)
	return revs, ctx.Err()
}

func (s s3) Delete(ctx context.Context, kind storage.Kind, rev digest.Digest) error {
	name, err := storage.Name(kind, rev)
	if err != nil {
		return err
	}
	return s3Error(s.client.RemoveObject(ctx, s.bucket, s.key(name), minio.RemoveObjectOptions{}))
}

func isExists(err error) bool {
	var api minio.ErrorResponse
	return errors.As(err, &api) && (api.Code == "PreconditionFailed" || api.Code == "ConditionalRequestConflict")
}

func s3Error(err error) error {
	if err == nil {
		return nil
	}
	var api minio.ErrorResponse
	if errors.As(err, &api) && (api.Code == "NoSuchKey" || api.Code == "NotFound") {
		return fmt.Errorf("%w: %w", storage.ErrNotFound, err)
	}
	return err
}
