package oci

import (
	"bytes"
	"context"
	"errors"
	"fmt"

	"github.com/enbu-net/enbu/pkg/storage"
	"github.com/opencontainers/go-digest"
	ocispec "github.com/opencontainers/image-spec/specs-go/v1"
	"oras.land/oras-go/v2/errdef"
	"oras.land/oras-go/v2/registry/remote"
)

type ociStore struct {
	repo *remote.Repository
	// packages deletes revisions, which plain OCI cannot; nil for registries
	// other than ghcr.io.
	packages *GHCRPackages
	// listing is the tags of the repository as this store last listed them.
	listing *storage.Listing
}

const (
	ociConfigMediaType = "application/vnd.enbu.config.v1+json"
)

func remoteError(err error) error {
	if errors.Is(err, errdef.ErrNotFound) {
		return fmt.Errorf("%w: %w", storage.ErrNotFound, err)
	}
	return err
}

// Delete removes the revision's package version through the registry
// provider. Without a provider's delete API a registry cannot do it.
func (s ociStore) Delete(ctx context.Context, kind storage.Kind, rev digest.Digest) error {
	// A layer has no package tag. Only the registry can reclaim it after
	// its last referencing manifest is gone.
	if s.packages == nil || !kind.ArtifactRoot() {
		return storage.ErrUnsupported
	}
	name, err := storage.Name(kind, rev)
	if err != nil {
		return err
	}
	if err := s.packages.DeleteTag(ctx, name); err != nil {
		if errors.Is(err, storage.ErrNotFound) {
			return s.confirmMissingDeleteTag(ctx, name, err)
		}
		return err
	}
	s.listing.Deleted(name)
	return nil
}

// CanDelete reports whether the registry has a provider delete API.
func (s ociStore) CanDelete() bool { return s.packages != nil }

func blobDescriptor(mediaType string, data []byte) ocispec.Descriptor {
	return ocispec.Descriptor{MediaType: mediaType, Digest: digest.FromBytes(data), Size: int64(len(data))}
}

// pushBlob uploads a blob. Only a blob many roots share (the config) is
// first checked for: a protocol object's bytes are new, so asking first
// would only add a round trip, and pushing a blob again is harmless.
func (s ociStore) pushBlob(ctx context.Context, desc ocispec.Descriptor, data []byte, shared bool) error {
	blobs := s.repo.Blobs()
	if shared {
		exists, err := blobs.Exists(ctx, desc)
		if err != nil {
			return remoteError(err)
		}
		if exists {
			return nil
		}
	}
	if err := blobs.Push(ctx, desc, bytes.NewReader(data)); err != nil && !errors.Is(err, errdef.ErrAlreadyExists) {
		return remoteError(err)
	}
	return nil
}
