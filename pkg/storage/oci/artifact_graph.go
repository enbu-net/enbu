package oci

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"maps"
	"slices"
	"sync"

	"github.com/enbu-net/enbu/pkg/storage"
	"github.com/opencontainers/go-digest"
	ocispec "github.com/opencontainers/image-spec/specs-go/v1"
	"oras.land/oras-go/v2/errdef"
)

const (
	artifactMediaType = "application/vnd.enbu.artifact.v1+cbor"
	artifactName      = "net.enbu.object"
	graphWidth        = 128
	graphLeaves       = 1024
)

// Each operation has its own pending descriptors. Only root tags participate
// in discovery. Layers are addressed by both the protocol name and OCI digest.
// mu guards the maps: an operation may read several roots at once.
type artifactGraph struct {
	ociStore
	mu      sync.Mutex
	pending map[string]ocispec.Descriptor
	layers  map[string]ocispec.Descriptor
	roots   map[digest.Digest]digest.Digest
}

func (g *artifactGraph) PrefersParallelReads() bool { return true }

func (g *artifactGraph) UsesArtifactGraph() bool { return true }

func (g *artifactGraph) ForOperation() storage.Store { return g.graph() }

func (s ociStore) graph() *artifactGraph {
	s.listing = &storage.Listing{}
	if s.packages != nil {
		s.packages = s.packages.forOperation()
	}
	return &artifactGraph{
		ociStore: s, pending: map[string]ocispec.Descriptor{},
		layers: map[string]ocispec.Descriptor{}, roots: map[digest.Digest]digest.Digest{},
	}
}

func (g *artifactGraph) Publish(ctx context.Context, o storage.Object) error {
	if !o.Kind.ArtifactObject() {
		return storage.ErrUnsupported
	}
	if err := storage.ValidateObject(o); err != nil {
		return err
	}
	name, err := storage.Name(o.Kind, o.Rev)
	if err != nil {
		return err
	}
	desc := blobDescriptor(artifactMediaType, o.Head)
	desc.Annotations = map[string]string{artifactName: name}
	if err := g.pushBlob(ctx, desc, o.Head, false); err != nil {
		return err
	}
	if !o.Kind.ArtifactRoot() {
		g.mu.Lock()
		defer g.mu.Unlock()
		if len(g.pending) >= graphWidth*graphLeaves-1 {
			return storage.ErrTooLarge
		}
		g.pending[name] = desc
		return nil
	}
	config := blobDescriptor(ociConfigMediaType, []byte("{}"))
	if err := g.pushBlob(ctx, config, []byte("{}"), true); err != nil {
		return err
	}
	g.mu.Lock()
	layers := make([]ocispec.Descriptor, 1, len(g.pending)+1)
	layers[0] = desc
	for _, key := range slices.Sorted(maps.Keys(g.pending)) {
		layers = append(layers, g.pending[key])
	}
	g.mu.Unlock()
	if err := g.anchor(ctx, name, &config, layers); err != nil {
		return err
	}
	g.mu.Lock()
	maps.Copy(g.layers, g.pending)
	clear(g.pending)
	g.mu.Unlock()
	g.listing.Published(name)
	return nil
}

func (g *artifactGraph) anchor(ctx context.Context, name string, config *ocispec.Descriptor, layers []ocispec.Descriptor) error {
	index := ocispec.Index{SchemaVersion: 2, MediaType: ocispec.MediaTypeImageIndex}
	for page := range slices.Chunk(layers, graphWidth) {
		raw, err := json.Marshal(ocispec.Manifest{SchemaVersion: 2, MediaType: ocispec.MediaTypeImageManifest, Config: *config, Layers: page})
		if err != nil {
			return err
		}
		leaf := blobDescriptor(ocispec.MediaTypeImageManifest, raw)
		if len(layers) <= graphWidth {
			return g.tag(ctx, name, &leaf, raw)
		}
		if err := g.repo.Push(ctx, leaf, bytes.NewReader(raw)); err != nil && !errors.Is(err, errdef.ErrAlreadyExists) {
			return remoteError(err)
		}
		if _, err := fetchLimited(ctx, g.repo, leaf, storage.MaxHeadBytes); err != nil {
			return err
		}
		index.Manifests = append(index.Manifests, leaf)
	}
	raw, err := json.Marshal(index)
	if err != nil {
		return err
	}
	desc := blobDescriptor(ocispec.MediaTypeImageIndex, raw)
	return g.tag(ctx, name, &desc, raw)
}

func (g *artifactGraph) tag(ctx context.Context, name string, desc *ocispec.Descriptor, body []byte) error {
	prior, err := g.repo.Resolve(ctx, name)
	switch {
	case err == nil:
		if prior.Digest != desc.Digest {
			return storage.ErrCorrupt
		}
	case errors.Is(err, errdef.ErrNotFound):
		if err := g.repo.PushReference(ctx, *desc, bytes.NewReader(body), name); err != nil {
			return remoteError(err)
		}
	default:
		return remoteError(err)
	}
	back, err := g.repo.Resolve(ctx, name)
	if err != nil {
		return remoteError(err)
	}
	if back.Digest != desc.Digest {
		return storage.ErrCorrupt
	}
	return nil
}
