package oci

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/enbu-net/enbu/pkg/storage"
	"github.com/opencontainers/go-digest"
	ocispec "github.com/opencontainers/image-spec/specs-go/v1"
	"oras.land/oras-go/v2/errdef"
)

// IndexArtifactManifest records a locator from a restored replica. FetchHead
// still verifies the selected layer against its own protocol address.
func (g *artifactGraph) IndexArtifactManifest(manifest, commit digest.Digest) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.roots[manifest] = commit
}

// IndexArtifactRoot reads only a root's manifest pages, so the layers it
// published can be located, without downloading the root itself.
func (g *artifactGraph) IndexArtifactRoot(ctx context.Context, kind storage.Kind, rev digest.Digest) error {
	if !kind.ArtifactRoot() {
		return storage.ErrUnsupported
	}
	name, err := storage.Name(kind, rev)
	if err != nil {
		return err
	}
	_, err = g.root(ctx, name)
	return err
}

// located finds a dependency's layer among those this operation has seen.
func (g *artifactGraph) located(name string) (ocispec.Descriptor, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if d, ok := g.pending[name]; ok {
		return d, true
	}
	d, ok := g.layers[name]
	return d, ok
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
	if d, ok := g.located(name); ok {
		return d, nil
	}
	g.mu.Lock()
	commit, ok := g.roots[rev]
	g.mu.Unlock()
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
	d, ok := g.located(name)
	if !ok {
		return ocispec.Descriptor{}, storage.ErrNotFound
	}
	return d, nil
}

// root reads a root's manifest (or index) by its tag in one request, so a
// single-page root costs that request and its first layer, not also a
// separate tag resolution.
func (g *artifactGraph) root(ctx context.Context, name string) (ocispec.Descriptor, error) {
	desc, body, err := g.fetchTag(ctx, name)
	if err != nil {
		return ocispec.Descriptor{}, err
	}
	pages, err := rootPages(&desc, body)
	if err != nil {
		return ocispec.Descriptor{}, err
	}
	var first ocispec.Descriptor
	for i := range pages {
		known := body
		if pages[i].Digest != desc.Digest {
			known = nil
		}
		page, err := g.page(ctx, &pages[i], known)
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
		if err := g.index(page); err != nil {
			return ocispec.Descriptor{}, err
		}
	}
	return first, nil
}

// index records where a root's dependency layers are.
func (g *artifactGraph) index(page []ocispec.Descriptor) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	for j := range page {
		key := page[j].Annotations[artifactName]
		if !strings.HasPrefix(key, storage.ArtifactPrefix) || len(key) > 128 {
			return storage.ErrCorrupt
		}
		g.layers[key] = page[j]
	}
	return nil
}

// fetchTag reads the manifest a tag names and checks it against the size
// and digest the registry declared for it.
func (g *artifactGraph) fetchTag(ctx context.Context, name string) (ocispec.Descriptor, []byte, error) {
	desc, reader, err := g.repo.FetchReference(ctx, name)
	if err != nil {
		return ocispec.Descriptor{}, nil, remoteError(err)
	}
	defer func() { _ = reader.Close() }()
	if desc.Size < 0 || desc.Size > storage.MaxHeadBytes {
		return ocispec.Descriptor{}, nil, storage.ErrTooLarge
	}
	body, err := io.ReadAll(io.LimitReader(reader, storage.MaxHeadBytes+1))
	if err != nil {
		return ocispec.Descriptor{}, nil, err
	}
	if int64(len(body)) != desc.Size || digest.FromBytes(body) != desc.Digest {
		return ocispec.Descriptor{}, nil, fmt.Errorf("%w: OCI manifest size or digest mismatch", storage.ErrCorrupt)
	}
	return desc, body, nil
}

// rootPages lists the manifest pages of a root from its tagged body.
func rootPages(desc *ocispec.Descriptor, body []byte) ([]ocispec.Descriptor, error) {
	if desc.MediaType == ocispec.MediaTypeImageManifest {
		return []ocispec.Descriptor{*desc}, nil
	}
	if desc.MediaType != ocispec.MediaTypeImageIndex {
		return nil, storage.ErrCorrupt
	}
	var index ocispec.Index
	if json.Unmarshal(body, &index) != nil || index.SchemaVersion != 2 || index.MediaType != desc.MediaType || len(index.Manifests) == 0 || len(index.Manifests) > graphLeaves {
		return nil, storage.ErrCorrupt
	}
	return index.Manifests, nil
}

// page parses one manifest page, fetching it unless known holds its bytes.
func (g *artifactGraph) page(ctx context.Context, desc *ocispec.Descriptor, known []byte) ([]ocispec.Descriptor, error) {
	if desc.MediaType != ocispec.MediaTypeImageManifest || desc.Digest.Validate() != nil {
		return nil, storage.ErrCorrupt
	}
	raw := known
	if raw == nil {
		var err error
		if raw, err = fetchLimited(ctx, g.repo, *desc, storage.MaxHeadBytes); err != nil {
			return nil, err
		}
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
