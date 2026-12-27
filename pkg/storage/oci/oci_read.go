package oci

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"

	"github.com/enbu-net/enbu/pkg/storage"
	"github.com/opencontainers/go-digest"
	ocispec "github.com/opencontainers/image-spec/specs-go/v1"
	"oras.land/oras-go/v2/errdef"
	"oras.land/oras-go/v2/registry/remote"
	"oras.land/oras-go/v2/registry/remote/errcode"
)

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
	b, err := readDescriptorBody(reader, d.Size)
	if err != nil {
		return nil, err
	}
	if digest.FromBytes(b) != d.Digest {
		return nil, fmt.Errorf("%w: OCI object size or digest mismatch", storage.ErrCorrupt)
	}
	return b, nil
}

// readDescriptorBody reads a size that fetchLimited has already bounded.
// A descriptor declares its length: reserve it once, then read one extra byte
// to detect a longer body without allocating or transferring the rest.
func readDescriptorBody(reader io.Reader, size int64) ([]byte, error) {
	// ReadFrom needs a little spare capacity for its final EOF read.
	var body bytes.Buffer
	body.Grow(int(size) + 512)
	if _, err := body.ReadFrom(io.LimitReader(reader, size+1)); err != nil {
		return nil, err
	}
	if int64(body.Len()) != size {
		return nil, fmt.Errorf("%w: OCI object size mismatch", storage.ErrCorrupt)
	}
	return body.Bytes(), nil
}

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

// At 100 names per page this covers the entire raw entry budget with
// room for short pages, while bounding even a run of empty pages.
const tagListMaxPages = 4096

// tags lists every tag of the repository, once for the questions of one
// operation (Listing).
func (s ociStore) tags(ctx context.Context, question string) ([]string, error) {
	return s.listing.Names(question, func() ([]string, error) {
		var names []string
		var budget storage.ListingBudget
		started := false
		err := s.repo.Tags(ctx, "", func(tags []string) error {
			started = true
			for _, name := range tags {
				if err := budget.Add(name); err != nil {
					return err
				}
			}
			names = append(names, tags...)
			return nil
		})
		if errors.Is(err, errdef.ErrTooManyPages) {
			return nil, storage.ErrDiscoveryLimit
		}
		// A missing continuation is not an empty repository.
		if !started && (errors.Is(err, errdef.ErrNotFound) || repositoryUnknown(err)) {
			return nil, nil // nothing was ever published here
		}
		return names, remoteError(err)
	})
}

func (s ociStore) Discover(ctx context.Context, kind storage.Kind) ([]digest.Digest, error) {
	prefix, err := storage.NamePrefix(kind)
	if err != nil {
		return nil, err
	}
	tags, err := s.tags(ctx, prefix)
	if err != nil {
		return nil, err
	}
	revs := make([]digest.Digest, 0, min(len(tags), storage.MaxDiscoveryRefs(kind)))
	// The raw listing has already charged for each occurrence, including
	// page overlap. Charge the result budget only for distinct references.
	seen := make(map[digest.Digest]bool)
	for _, tag := range tags {
		rev, ok := storage.RevFromName(prefix, tag)
		if !ok || seen[rev] {
			continue
		}
		revs, err = storage.AppendDiscoveryRef(revs, kind, rev)
		if err != nil {
			return nil, err
		}
		seen[rev] = true
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	slices.Sort(revs)
	return revs, nil
}
