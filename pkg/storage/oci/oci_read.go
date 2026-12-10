package oci

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"

	"github.com/enbu-net/enbu/pkg/storage"
	"github.com/opencontainers/go-digest"
	ocispec "github.com/opencontainers/image-spec/specs-go/v1"
	"oras.land/oras-go/v2/errdef"
	"oras.land/oras-go/v2/registry/remote"
	"oras.land/oras-go/v2/registry/remote/errcode"
)

func headMediaType(kind storage.Kind) string {
	if kind.ArtifactObject() {
		return "application/vnd.enbu.artifact.v2+cbor"
	}
	return ociHeadMediaType
}

// fetchLimited reads a descriptor of at most limit bytes and checks its digest.
func fetchLimited(ctx context.Context, r *remote.Repository, d ocispec.Descriptor, limit int64) ([]byte, error) {
	if d.Size < 0 || d.Size > limit {
		return nil, storage.ErrTooLarge
	}
	reader, err := r.Fetch(ctx, d)
	if err != nil {
		return nil, remoteError(err)
	}
	defer func() { _ = reader.Close() }()
	b, err := io.ReadAll(io.LimitReader(reader, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(b)) != d.Size || digest.FromBytes(b) != d.Digest {
		return nil, fmt.Errorf("%w: OCI object size or digest mismatch", storage.ErrCorrupt)
	}
	return b, nil
}

// manifest resolves the tag of an object and reads its manifest. Its layers
// are SHA-256 descriptors, as registries require, so the head the revision
// names is checked once fetched (FetchHead).
func (s ociStore) manifest(ctx context.Context, kind storage.Kind, scope string, rev digest.Digest) (ocispec.Manifest, string, error) {
	name, err := storage.Name(kind, scope, rev)
	if err != nil {
		return ocispec.Manifest{}, "", err
	}
	desc, err := s.repo.Resolve(ctx, name)
	if err != nil {
		return ocispec.Manifest{}, "", remoteError(err)
	}
	raw, err := fetchLimited(ctx, s.repo, desc, storage.MaxHeadBytes)
	if err != nil {
		return ocispec.Manifest{}, "", err
	}
	var m ocispec.Manifest
	if err := json.Unmarshal(raw, &m); err != nil {
		return ocispec.Manifest{}, "", fmt.Errorf("%w: manifest: %w", storage.ErrCorrupt, err)
	}
	if len(m.Layers) == 0 || len(m.Layers) > maxOCILayers || m.Layers[0].MediaType != headMediaType(kind) || kind.ArtifactObject() && len(m.Layers) != 1 {
		return ocispec.Manifest{}, "", fmt.Errorf("%w: manifest of %s does not match its name", storage.ErrCorrupt, name)
	}
	return m, name, nil
}

func (s ociStore) FetchHead(ctx context.Context, kind storage.Kind, scope string, rev digest.Digest) ([]byte, error) {
	m, _, err := s.manifest(ctx, kind, scope, rev)
	if err != nil {
		return nil, err
	}
	head, err := fetchLimited(ctx, s.repo, m.Layers[0], kind.HeadLimit())
	if err != nil {
		return nil, err
	}
	if storage.Sum(head) != rev {
		return nil, fmt.Errorf("%w: head does not match its revision", storage.ErrCorrupt)
	}
	return head, nil
}

func (s ociStore) OpenPayload(ctx context.Context, kind storage.Kind, scope string, rev digest.Digest) (io.ReadCloser, error) {
	m, name, err := s.manifest(ctx, kind, scope, rev)
	if err != nil {
		return nil, err
	}
	if len(m.Layers) != maxOCILayers || m.Layers[1].MediaType != ociPayloadMediaType {
		return nil, fmt.Errorf("%w: %s has no payload", storage.ErrNotFound, name)
	}
	layer := m.Layers[1]
	if err := layer.Digest.Validate(); err != nil {
		return nil, fmt.Errorf("%w: invalid OCI payload digest: %w", storage.ErrCorrupt, err)
	}
	if layer.Size < 0 || layer.Size > storage.MaxPayloadBytes {
		return nil, storage.ErrTooLarge
	}
	rc, err := s.repo.Fetch(ctx, layer)
	if err != nil {
		return nil, remoteError(err)
	}
	return newVerifyReader(rc, layer), nil
}

// verifyReader fails at the end unless the bytes are the layer the manifest names.
type verifyReader struct {
	rc   io.ReadCloser
	v    digest.Verifier
	want int64
	n    int64
	err  error
}

func newVerifyReader(rc io.ReadCloser, d ocispec.Descriptor) io.ReadCloser {
	return &verifyReader{rc: rc, v: d.Digest.Verifier(), want: d.Size}
}

func (r *verifyReader) Read(p []byte) (int, error) {
	if r.err != nil {
		return 0, r.err
	}
	n, err := r.rc.Read(p)
	r.n += int64(n)
	_, _ = r.v.Write(p[:n])
	if r.n > r.want {
		r.err = fmt.Errorf("%w: payload is larger than its layer", storage.ErrCorrupt)
		return 0, r.err
	}
	if errors.Is(err, io.EOF) && (r.n != r.want || !r.v.Verified()) {
		r.err = fmt.Errorf("%w: payload does not match its layer", storage.ErrCorrupt)
		return n, r.err
	}
	return n, err
}

func (r *verifyReader) Close() error { return r.rc.Close() }

// repositoryUnknown reports a registry's "name unknown" answer, which is how
// one that creates repositories on first push (zot, GHCR) answers a listing of
// a repository that has never been pushed to.
func repositoryUnknown(err error) bool {
	var resp *errcode.ErrorResponse
	return errors.As(err, &resp) && resp.StatusCode == http.StatusNotFound
}

// tagListPageSize asks the registry for this many tags a page, so a listing
// takes fewer requests; a registry may answer with fewer (GHCR about 100).
// Listings do not start part way with "last": a registry may drop the first
// tag after a "last" that is not itself a tag (distribution does).
const tagListPageSize = 1000

// scopesQuestion is the question Scopes asks the listing; no name prefix,
// which every other question is, lacks a "-".
const scopesQuestion = "scopes"

// tags lists every tag of the repository, once for the questions of one
// operation (Listing).
func (s ociStore) tags(ctx context.Context, question string) ([]string, error) {
	return s.listing.Names(question, func() ([]string, error) {
		var names []string
		var budget storage.ListingBudget
		err := s.repo.Tags(ctx, "", func(tags []string) error {
			for _, name := range tags {
				if err := budget.Add(name); err != nil {
					return err
				}
			}
			names = append(names, tags...)
			return nil
		})
		if errors.Is(err, errdef.ErrNotFound) || repositoryUnknown(err) {
			return nil, nil // nothing was ever published here
		}
		return names, remoteError(err)
	})
}

func (s ociStore) Discover(ctx context.Context, kind storage.Kind, scope string) ([]digest.Digest, error) {
	prefix, err := storage.NamePrefix(kind, scope)
	if err != nil {
		return nil, err
	}
	tags, err := s.tags(ctx, prefix)
	if err != nil {
		return nil, err
	}
	var revs []digest.Digest
	for _, tag := range tags {
		if rev, ok := storage.RevFromName(prefix, tag); ok {
			revs, err = storage.AppendDiscoveryRef(revs, kind, rev)
			if err != nil {
				return nil, err
			}
		}
	}
	slices.Sort(revs)
	return revs, nil
}

// DiscoverRequests lists the join requests, which anyone who can write to
// storage can flood. Registries list tags in lexical order, which for request
// names is newest first, so the listing starts at the first request name and
// stops past the last one or at MaxRequestRefs instead of reading every tag;
// it is not kept for other questions.
func (s ociStore) DiscoverRequests(ctx context.Context) ([]storage.RequestRef, error) {
	prefix := storage.RequestsPrefix()
	var refs []storage.RequestRef
	var budget storage.ListingBudget
	collect := func(tags []string) error {
		for _, tag := range tags {
			if err := budget.Add(tag); err != nil {
				return err
			}
			if !strings.HasPrefix(tag, prefix) && tag > prefix {
				return errListed
			}
			if ref, ok := storage.RequestFromName(tag); ok {
				refs = append(refs, ref)
				if len(refs) >= storage.MaxRequestRefs {
					return errListed
				}
			}
		}
		return nil
	}
	if tags, ok := s.listing.Known(prefix); ok {
		return requestsFromTags(tags), nil
	}
	err := s.repo.Tags(ctx, prefix, collect)
	if errors.Is(err, errdef.ErrNotFound) || repositoryUnknown(err) {
		return nil, nil // nothing was ever published here
	}
	if err != nil && !errors.Is(err, errListed) {
		return nil, remoteError(err)
	}
	return storage.NewestRequests(refs), nil
}

// errListed stops a listing that has read all it needs.
var errListed = errors.New("listed enough")

func (s ociStore) Scopes(ctx context.Context) ([]string, error) {
	tags, err := s.tags(ctx, scopesQuestion)
	if err != nil {
		return nil, err
	}
	return storage.BoundedScopes(tags)
}

// requestsFromTags scans a cached listing that may include out-of-order local publications.
func requestsFromTags(tags []string) []storage.RequestRef {
	var refs []storage.RequestRef
	for _, tag := range tags {
		if ref, ok := storage.RequestFromName(tag); ok {
			refs = append(refs, ref)
		}
	}
	return storage.NewestRequests(refs)
}
