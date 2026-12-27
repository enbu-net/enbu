package app

import (
	"context"
	"path/filepath"

	"github.com/enbu-net/enbu/pkg/storage"
	"github.com/enbu-net/enbu/pkg/storage/local"
	"github.com/opencontainers/go-digest"
)

// Cache only immutable metadata for previews. Discovery always goes to the
// backend. Neither activation of a new baseline nor deletion uses this cache.
type artifactMetadataStore struct {
	storage.Store
	cache storage.Store
}

func artifactCache(remote storage.Store, dir string) storage.Store {
	return &artifactMetadataStore{Store: remote, cache: local.New(filepath.Join(dir, "metadata"))}
}

func (s *artifactMetadataStore) PrefersParallelReads() bool {
	return storage.PrefersParallelReads(s.Store)
}

func (s *artifactMetadataStore) FetchHead(ctx context.Context, kind storage.Kind, ref digest.Digest) ([]byte, error) {
	if !kind.ArtifactObject() || kind == storage.ArtifactChunk || kind == storage.ArtifactManifest {
		return s.Store.FetchHead(ctx, kind, ref)
	}
	if raw, err := s.cache.FetchHead(ctx, kind, ref); err == nil && storage.Sum(raw) == ref {
		return raw, nil
	}
	raw, err := s.Store.FetchHead(ctx, kind, ref)
	if err != nil {
		return nil, err
	}
	if storage.Sum(raw) != ref {
		return nil, storage.ErrCorrupt
	}
	// Cache writes are optional. A full or damaged cache can be rebuilt.
	_ = s.cache.Publish(ctx, storage.Object{Kind: kind, Rev: ref, Head: raw})
	return raw, nil
}
