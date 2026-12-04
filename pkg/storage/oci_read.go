package storage

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"

	"github.com/opencontainers/go-digest"
	ocispec "github.com/opencontainers/image-spec/specs-go/v1"
	"oras.land/oras-go/v2/errdef"
	"oras.land/oras-go/v2/registry/remote"
	"oras.land/oras-go/v2/registry/remote/errcode"
)

// fetchLimited reads a descriptor of at most limit bytes and checks its digest.
func fetchLimited(ctx context.Context, r *remote.Repository, d ocispec.Descriptor, limit int64) ([]byte, error) {
	if d.Size < 0 || d.Size > limit {
		return nil, ErrTooLarge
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
		return nil, fmt.Errorf("%w: OCI object size or digest mismatch", ErrCorrupt)
	}
	return b, nil
}

// manifest resolves the tag of an object and reads its manifest. Its layers
// are SHA-256 descriptors, as registries require, so the head the revision
// names is checked once fetched (FetchHead).
func (s ociStore) manifest(ctx context.Context, kind Kind, scope string, rev digest.Digest) (ocispec.Manifest, string, error) {
	name, err := Name(kind, scope, rev)
	if err != nil {
		return ocispec.Manifest{}, "", err
	}
	desc, err := s.repo.Resolve(ctx, name)
	if err != nil {
		return ocispec.Manifest{}, "", remoteError(err)
	}
	raw, err := fetchLimited(ctx, s.repo, desc, MaxHeadBytes)
	if err != nil {
		return ocispec.Manifest{}, "", err
	}
	var m ocispec.Manifest
	if err := json.Unmarshal(raw, &m); err != nil {
		return ocispec.Manifest{}, "", fmt.Errorf("%w: manifest: %w", ErrCorrupt, err)
	}
	if len(m.Layers) == 0 || len(m.Layers) > maxOCILayers || m.Layers[0].MediaType != ociHeadMediaType {
		return ocispec.Manifest{}, "", fmt.Errorf("%w: manifest of %s does not match its name", ErrCorrupt, name)
	}
	return m, name, nil
}

func (s ociStore) FetchHead(ctx context.Context, kind Kind, scope string, rev digest.Digest) ([]byte, error) {
	m, _, err := s.manifest(ctx, kind, scope, rev)
	if err != nil {
		return nil, err
	}
	head, err := fetchLimited(ctx, s.repo, m.Layers[0], MaxHeadBytes)
	if err != nil {
		return nil, err
	}
	if Sum(head) != rev {
		return nil, fmt.Errorf("%w: head does not match its revision", ErrCorrupt)
	}
	return head, nil
}

func (s ociStore) OpenPayload(ctx context.Context, kind Kind, scope string, rev digest.Digest) (io.ReadCloser, error) {
	m, name, err := s.manifest(ctx, kind, scope, rev)
	if err != nil {
		return nil, err
	}
	if len(m.Layers) != maxOCILayers || m.Layers[1].MediaType != ociPayloadMediaType {
		return nil, fmt.Errorf("%w: %s has no payload", ErrNotFound, name)
	}
	layer := m.Layers[1]
	if err := layer.Digest.Validate(); err != nil {
		return nil, fmt.Errorf("%w: invalid OCI payload digest: %w", ErrCorrupt, err)
	}
	if layer.Size < 0 || layer.Size > MaxPayloadBytes {
		return nil, ErrTooLarge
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
		r.err = fmt.Errorf("%w: payload is larger than its layer", ErrCorrupt)
		return 0, r.err
	}
	if errors.Is(err, io.EOF) && (r.n != r.want || !r.v.Verified()) {
		r.err = fmt.Errorf("%w: payload does not match its layer", ErrCorrupt)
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
		err := s.repo.Tags(ctx, "", func(tags []string) error {
			names = append(names, tags...)
			return nil
		})
		if errors.Is(err, errdef.ErrNotFound) || repositoryUnknown(err) {
			return nil, nil // nothing was ever published here
		}
		return names, remoteError(err)
	})
}

func (s ociStore) Discover(ctx context.Context, kind Kind, scope string) ([]digest.Digest, error) {
	prefix, err := namePrefix(kind, scope)
	if err != nil {
		return nil, err
	}
	tags, err := s.tags(ctx, prefix)
	if err != nil {
		return nil, err
	}
	var revs []digest.Digest
	for _, tag := range tags {
		if rev, ok := revFromName(prefix, tag); ok {
			revs = append(revs, rev)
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
func (s ociStore) DiscoverRequests(ctx context.Context) ([]RequestRef, error) {
	prefix := requestsPrefix()
	var refs []RequestRef
	collect := func(tags []string) error {
		for _, tag := range tags {
			if !strings.HasPrefix(tag, prefix) && tag > prefix {
				return errListed
			}
			if ref, ok := requestFromName(tag); ok {
				refs = append(refs, ref)
				if len(refs) >= MaxRequestRefs {
					return errListed
				}
			}
		}
		return nil
	}
	if tags, ok := s.listing.Known(prefix); ok {
		// A listing in hand may hold names this store added out of order.
		for _, tag := range tags {
			if ref, ok := requestFromName(tag); ok {
				refs = append(refs, ref)
			}
		}
		return NewestRequests(refs), nil
	}
	err := s.repo.Tags(ctx, prefix, collect)
	if errors.Is(err, errdef.ErrNotFound) || repositoryUnknown(err) {
		return nil, nil // nothing was ever published here
	}
	if err != nil && !errors.Is(err, errListed) {
		return nil, remoteError(err)
	}
	return NewestRequests(refs), nil
}

// errListed stops a listing that has read all it needs.
var errListed = errors.New("listed enough")

func (s ociStore) Scopes(ctx context.Context) ([]string, error) {
	tags, err := s.tags(ctx, scopesQuestion)
	if err != nil {
		return nil, err
	}
	return sortedScopes(tags), nil
}
