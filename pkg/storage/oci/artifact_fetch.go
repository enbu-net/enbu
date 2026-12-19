package oci

import (
	"context"
	"encoding/json"
	"errors"
	"strings"

	"github.com/enbu-net/enbu/pkg/storage"
	"github.com/opencontainers/go-digest"
	ocispec "github.com/opencontainers/image-spec/specs-go/v1"
	"oras.land/oras-go/v2/errdef"
)

// IndexArtifactManifest records a locator from a restored replica. FetchHead
// still verifies the selected layer against its own protocol address.
func (g *artifactGraph) IndexArtifactManifest(manifest, commit digest.Digest) {
	g.roots[manifest] = commit
}

// A root populates the operation's locator index. Only manifest pages are
// fetched here. Reading one dependency never downloads its sibling layers.
func (g *artifactGraph) FetchHead(ctx context.Context, kind storage.Kind, rev digest.Digest) ([]byte, error) {
	name, err := storage.Name(kind, rev)
	if err != nil {
		return nil, err
	}
	var layer ocispec.Descriptor
	if kind.ArtifactRoot() {
		layer, err = g.root(ctx, name)
	} else {
		layer, err = g.dependency(ctx, name, kind, rev)
	}
	if err != nil {
		return nil, err
	}
	raw, err := fetchLimited(ctx, g.repo, layer, kind.HeadLimit())
	if err != nil {
		return nil, err
	}
	if storage.Sum(raw) != rev {
		return nil, storage.ErrCorrupt
	}
	return raw, nil
}

func (g *artifactGraph) dependency(ctx context.Context, name string, kind storage.Kind, rev digest.Digest) (ocispec.Descriptor, error) {
	if d, ok := g.pending[name]; ok {
		return d, nil
	}
	if d, ok := g.layers[name]; ok {
		return d, nil
	}
	commit, ok := g.roots[rev]
	if !ok || kind != storage.ArtifactManifest {
		return ocispec.Descriptor{}, storage.ErrNotFound
	}
	// The first read of a blob opens its manifest before any child. The
	// Commit's OCI pages locate the whole tree without fetching the Commit.
	root, err := storage.Name(storage.ArtifactCommit, commit)
	if err != nil {
		return ocispec.Descriptor{}, err
	}
	if _, err := g.root(ctx, root); err != nil {
		return ocispec.Descriptor{}, err
	}
	d, ok := g.layers[name]
	if !ok {
		return ocispec.Descriptor{}, storage.ErrNotFound
	}
	return d, nil
}

func (g *artifactGraph) root(ctx context.Context, name string) (ocispec.Descriptor, error) {
	desc, err := g.repo.Resolve(ctx, name)
	if err != nil {
		return ocispec.Descriptor{}, remoteError(err)
	}
	pages, err := g.pages(ctx, &desc)
	if err != nil {
		return ocispec.Descriptor{}, err
	}
	var first ocispec.Descriptor
	for i := range pages {
		page, err := g.page(ctx, &pages[i])
		if err != nil {
			return ocispec.Descriptor{}, err
		}
		if i == 0 {
			first = page[0]
			if first.Annotations[artifactName] != name {
				return ocispec.Descriptor{}, storage.ErrCorrupt
			}
			page = page[1:]
		}
		for j := range page {
			key := page[j].Annotations[artifactName]
			if !strings.HasPrefix(key, storage.ArtifactPrefix) || len(key) > 128 {
				return ocispec.Descriptor{}, storage.ErrCorrupt
			}
			g.layers[key] = page[j]
		}
	}
	return first, nil
}

func (g *artifactGraph) pages(ctx context.Context, desc *ocispec.Descriptor) ([]ocispec.Descriptor, error) {
	if desc.MediaType == ocispec.MediaTypeImageManifest {
		return []ocispec.Descriptor{*desc}, nil
	}
	if desc.MediaType != ocispec.MediaTypeImageIndex {
		return nil, storage.ErrCorrupt
	}
	raw, err := fetchLimited(ctx, g.repo, *desc, storage.MaxHeadBytes)
	if err != nil {
		return nil, err
	}
	var index ocispec.Index
	if json.Unmarshal(raw, &index) != nil || index.SchemaVersion != 2 || index.MediaType != desc.MediaType || len(index.Manifests) == 0 || len(index.Manifests) > graphLeaves {
		return nil, storage.ErrCorrupt
	}
	return index.Manifests, nil
}

func (g *artifactGraph) page(ctx context.Context, desc *ocispec.Descriptor) ([]ocispec.Descriptor, error) {
	if desc.MediaType != ocispec.MediaTypeImageManifest || desc.Digest.Validate() != nil {
		return nil, storage.ErrCorrupt
	}
	raw, err := fetchLimited(ctx, g.repo, *desc, storage.MaxHeadBytes)
	if err != nil {
		return nil, err
	}
	var m ocispec.Manifest
	if json.Unmarshal(raw, &m) != nil || m.SchemaVersion != 2 || m.MediaType != desc.MediaType || len(m.Layers) == 0 || len(m.Layers) > graphWidth {
		return nil, storage.ErrCorrupt
	}
	for i := range m.Layers {
		d := &m.Layers[i]
		if d.MediaType != artifactMediaType || d.Digest.Validate() != nil || d.Size <= 0 || d.Size > storage.ArtifactChunk.HeadLimit() {
			return nil, storage.ErrCorrupt
		}
	}
	return m.Layers, nil
}

// Present answers for a root from its tag alone: a root whose tag resolves
// is still there, even when a layer under it is not.
func (g *artifactGraph) Present(ctx context.Context, kind storage.Kind, rev digest.Digest) (bool, error) {
	if !kind.ArtifactRoot() {
		_, err := g.FetchHead(ctx, kind, rev)
		if errors.Is(err, storage.ErrNotFound) {
			return false, nil
		}
		return err == nil, err
	}
	name, err := storage.Name(kind, rev)
	if err != nil {
		return false, err
	}
	if _, err := g.repo.Resolve(ctx, name); err != nil {
		if errors.Is(err, errdef.ErrNotFound) {
			return false, nil
		}
		return false, remoteError(err)
	}
	return true, nil
}
