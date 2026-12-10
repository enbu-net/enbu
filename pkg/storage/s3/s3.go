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

// open returns an object for ranged reads and its size.
func (s s3) open(ctx context.Context, name string) (*minio.Object, int64, error) {
	obj, err := s.client.GetObject(ctx, s.bucket, s.key(name), minio.GetObjectOptions{})
	if err != nil {
		return nil, 0, s3Error(err)
	}
	info, err := obj.Stat()
	if err != nil {
		_ = obj.Close()
		return nil, 0, s3Error(err)
	}
	if info.Size > storage.MaxFrameBytes {
		_ = obj.Close()
		return nil, 0, storage.ErrTooLarge
	}
	return obj, info.Size, nil
}

func (s s3) readAll(ctx context.Context, name string) ([]byte, error) {
	obj, size, err := s.open(ctx, name)
	if err != nil {
		return nil, err
	}
	defer func() { _ = obj.Close() }()
	data := make([]byte, size)
	if _, err := obj.ReadAt(data, 0); err != nil && !errors.Is(err, io.EOF) {
		return nil, s3Error(err)
	}
	return data, nil
}

func (s s3) Publish(ctx context.Context, o storage.Object) error {
	if err := storage.ValidateObject(o); err != nil {
		return err
	}
	name, err := storage.Name(o.Kind, o.Scope, o.Rev)
	if err != nil {
		return err
	}
	data := storage.Frame(o)
	opts := minio.PutObjectOptions{ContentType: "application/octet-stream", DisableMultipart: true}
	opts.SetMatchETagExcept("*")
	_, err = s.client.PutObject(ctx, s.bucket, s.key(name), bytes.NewReader(data), int64(len(data)), opts)
	if err != nil && !isExists(err) {
		return s3Error(err)
	}
	if isExists(err) {
		// The name is taken. Names are content-derived, so it must hold exactly this object.
		got, err := s.readAll(ctx, name)
		if err != nil {
			return err
		}
		if !bytes.Equal(got, data) {
			return fmt.Errorf("%w: %s already holds different content", storage.ErrCorrupt, name)
		}
		return nil
	}
	// Read back by name: the size and the head, without transferring the payload.
	obj, size, err := s.open(ctx, name)
	if err != nil {
		return err
	}
	defer func() { _ = obj.Close() }()
	if size != int64(len(data)) {
		return fmt.Errorf("%w: %s has the wrong size after publishing", storage.ErrCorrupt, name)
	}
	_, _, err = storage.ReadHead(obj, size, o.Rev)
	return err
}

func (s s3) FetchHead(ctx context.Context, kind storage.Kind, scope string, rev digest.Digest) ([]byte, error) {
	name, err := storage.Name(kind, scope, rev)
	if err != nil {
		return nil, err
	}
	obj, size, err := s.open(ctx, name)
	if err != nil {
		return nil, err
	}
	defer func() { _ = obj.Close() }()
	head, _, err := storage.ReadHead(obj, size, rev)
	return head, err
}

func (s s3) OpenPayload(ctx context.Context, kind storage.Kind, scope string, rev digest.Digest) (io.ReadCloser, error) {
	name, err := storage.Name(kind, scope, rev)
	if err != nil {
		return nil, err
	}
	obj, size, err := s.open(ctx, name)
	if err != nil {
		return nil, err
	}
	_, offset, err := storage.ReadHead(obj, size, rev)
	if err != nil {
		_ = obj.Close()
		return nil, err
	}
	section, err := storage.PayloadSection(obj, size, offset)
	if err != nil {
		_ = obj.Close()
		return nil, err
	}
	return struct {
		io.Reader
		io.Closer
	}{section, obj}, nil
}

func (s s3) Discover(ctx context.Context, kind storage.Kind, scope string) ([]digest.Digest, error) {
	prefix, err := storage.NamePrefix(kind, scope)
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

// DiscoverRequests lists the join requests newest first: S3 lists keys in
// lexical order, which for request names is newest first, so it stops at
// MaxRequestRefs without listing the rest.
func (s s3) DiscoverRequests(ctx context.Context) ([]storage.RequestRef, error) {
	base := s.key("")
	var refs []storage.RequestRef
	var budget storage.ListingBudget
	listCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	// Iterate synchronously so stopping at the budget cannot prefetch another
	// page through the channel-based listing API.
	for entry := range s.client.ListObjectsIter(listCtx, s.bucket, minio.ListObjectsOptions{Prefix: base + storage.RequestsPrefix(), Recursive: true}) {
		if entry.Err != nil {
			return nil, s3Error(entry.Err)
		}
		if err := budget.Add(entry.Key); err != nil {
			return nil, err
		}
		name := strings.TrimPrefix(entry.Key, base)
		if !strings.HasPrefix(name, storage.RequestsPrefix()) && name > storage.RequestsPrefix() {
			break // past the request names
		}
		if ref, ok := storage.RequestFromName(name); ok {
			if refs = append(refs, ref); len(refs) >= storage.MaxRequestRefs {
				break
			}
		}
	}
	return storage.NewestRequests(refs), ctx.Err()
}

func (s s3) Scopes(ctx context.Context) ([]string, error) {
	base := s.key("")
	var names []string
	var budget storage.ListingBudget
	listCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	for _, kind := range []storage.Kind{storage.KindState, storage.KindCompaction} {
		letter, _ := kind.Letter()
		for entry := range s.client.ListObjectsIter(listCtx, s.bucket, minio.ListObjectsOptions{Prefix: base + letter + "-", Recursive: true}) {
			if entry.Err != nil {
				return nil, s3Error(entry.Err)
			}
			if err := budget.Add(entry.Key); err != nil {
				return nil, err
			}
			names = append(names, strings.TrimPrefix(entry.Key, base))
		}
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return storage.BoundedScopes(names)
}

func (s s3) Delete(ctx context.Context, kind storage.Kind, scope string, rev digest.Digest) error {
	name, err := storage.Name(kind, scope, rev)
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
