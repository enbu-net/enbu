package oci

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/enbu-net/enbu/pkg/storage"
	"github.com/opencontainers/go-digest"
	ocispec "github.com/opencontainers/image-spec/specs-go/v1"
	"oras.land/oras-go/v2/errdef"
	"oras.land/oras-go/v2/registry/remote"
	"oras.land/oras-go/v2/registry/remote/errcode"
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
	ociHeadMediaType    = "application/vnd.enbu.head.v1"
	ociPayloadMediaType = "application/vnd.enbu.payload.v1"
	ociConfigMediaType  = "application/vnd.enbu.config.v1+json"
)

func remoteError(err error) error {
	if errors.Is(err, errdef.ErrNotFound) {
		return fmt.Errorf("%w: %w", storage.ErrNotFound, err)
	}
	return err
}

// Delete removes the revision's package version through the registry
// provider. Without a provider's delete API a registry cannot do it.
func (s ociStore) Delete(ctx context.Context, kind storage.Kind, scope string, rev digest.Digest) error {
	// A layer has no package tag. Only the registry can reclaim it after
	// its last referencing manifest is gone.
	if s.packages == nil || kind.ArtifactObject() && !kind.ArtifactRoot() {
		return storage.ErrUnsupported
	}
	name, err := storage.Name(kind, scope, rev)
	if err != nil {
		return err
	}
	if err := s.packages.DeleteTag(ctx, name); err != nil {
		return err
	}
	s.listing.Deleted(name)
	return nil
}

func (s ociStore) ForOperation() storage.Store {
	s.listing = &storage.Listing{}
	return s
}

// CanDelete reports whether the registry has a provider delete API.
func (s ociStore) CanDelete() bool { return s.packages != nil }

func blobDescriptor(mediaType string, data []byte) ocispec.Descriptor {
	return ocispec.Descriptor{MediaType: mediaType, Digest: digest.FromBytes(data), Size: int64(len(data))}
}

// ociBlob is one blob a manifest names, with its content.
type ociBlob struct {
	desc ocispec.Descriptor
	data []byte
}

// maxOCILayers is the most layers a manifest has: the head and an optional payload.
const maxOCILayers = 2

// manifestFor builds the canonical manifest of an object: no timestamps and a
// fixed layer order (the head, then the payload), so publishing the same
// object twice is byte-identical. It returns every blob the manifest names.
func manifestFor(o storage.Object) (blobs []ociBlob, body []byte, desc ocispec.Descriptor, err error) {
	blobs = []ociBlob{{blobDescriptor(ociConfigMediaType, []byte("{}")), []byte("{}")}, {blobDescriptor(headMediaType(o.Kind), o.Head), o.Head}}
	if len(o.Payload) > 0 {
		blobs = append(blobs, ociBlob{blobDescriptor(ociPayloadMediaType, o.Payload), o.Payload})
	}
	layers := make([]ocispec.Descriptor, 0, maxOCILayers)
	for i := range blobs[1:] {
		layers = append(layers, blobs[1+i].desc)
	}
	body, err = json.Marshal(ocispec.Manifest{SchemaVersion: 2, MediaType: ocispec.MediaTypeImageManifest, Config: blobs[0].desc, Layers: layers})
	desc = blobDescriptor(ocispec.MediaTypeImageManifest, body)
	return blobs, body, desc, err
}

func (s ociStore) pushBlob(ctx context.Context, desc ocispec.Descriptor, data []byte) error {
	blobs := s.repo.Blobs()
	exists, err := blobs.Exists(ctx, desc)
	if err != nil {
		return remoteError(err)
	}
	if exists {
		return nil
	}
	if err := blobs.Push(ctx, desc, bytes.NewReader(data)); err != nil && !errors.Is(err, errdef.ErrAlreadyExists) {
		return remoteError(err)
	}
	return nil
}

// publishAttempts bounds how often Publish uploads blobs again that the
// registry dropped before the manifest naming them was read back (a registry GC
// of blobs no manifest referenced yet).
const publishAttempts = 3

var errBlobGone = errors.New("blob is missing after publish")

// blobUnknown reports a registry refusing a manifest because it lacks a blob
// the manifest names.
func blobUnknown(err error) bool {
	var resp *errcode.ErrorResponse
	if !errors.As(err, &resp) {
		return false
	}
	for _, e := range resp.Errors {
		if e.Code == errcode.ErrorCodeManifestBlobUnknown || e.Code == errcode.ErrorCodeBlobUnknown {
			return true
		}
	}
	return false
}

func (s ociStore) Publish(ctx context.Context, o storage.Object) error {
	if err := storage.ValidateObject(o); err != nil {
		return err
	}
	name, err := storage.Name(o.Kind, o.Scope, o.Rev)
	if err != nil {
		return err
	}
	for attempt := 1; ; attempt++ {
		err := s.publishOnce(ctx, name, o)
		if err == nil {
			s.listing.Published(name)
		}
		if !errors.Is(err, errBlobGone) || attempt == publishAttempts {
			// Not ErrNotFound: the object was published, not looked up.
			return err
		}
	}
}

// publishOnce uploads the blobs the registry lacks and the manifest, unless
// the tag already names it, and acknowledges only after reading the tag back
// and checking that the registry holds every blob the manifest names.
func (s ociStore) publishOnce(ctx context.Context, name string, o storage.Object) error {
	blobs, body, md, err := manifestFor(o)
	if err != nil {
		return err
	}
	current, err := s.repo.Resolve(ctx, name)
	switch {
	case err == nil && current.Digest != md.Digest:
		return fmt.Errorf("%w: tag %s already points at different content", storage.ErrCorrupt, name)
	case err != nil && !errors.Is(err, errdef.ErrNotFound):
		return remoteError(err)
	}
	for i := range blobs {
		if err := s.pushBlob(ctx, blobs[i].desc, blobs[i].data); err != nil {
			return err
		}
	}
	if err != nil { // not published yet
		if err := s.repo.PushReference(ctx, md, bytes.NewReader(body), name); err != nil {
			if blobUnknown(err) {
				return fmt.Errorf("%w: %w", errBlobGone, err)
			}
			return remoteError(err)
		}
	}
	back, err := s.repo.Resolve(ctx, name)
	if err != nil {
		return remoteError(err)
	}
	if back.Digest != md.Digest {
		return fmt.Errorf("%w: tag %s changed while publishing", storage.ErrCorrupt, name)
	}
	for i := range blobs {
		b := &blobs[i]
		ok, err := s.repo.Blobs().Exists(ctx, b.desc)
		if err != nil {
			return remoteError(err)
		}
		if !ok {
			return fmt.Errorf("%w: %s of %s", errBlobGone, b.desc.Digest, name)
		}
	}
	return nil
}
