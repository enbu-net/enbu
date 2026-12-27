package storage

import (
	"context"

	"github.com/opencontainers/go-digest"
)

// MapErrors passes every error s returns through mapErr, so a caller can
// reword a backend's failures without touching what the store does.
func MapErrors(s Store, mapErr func(error) error) Store {
	return errorMapper{Store: s, mapErr: mapErr}
}

type errorMapper struct {
	Store
	mapErr func(error) error
}

func (m errorMapper) wrap(err error) error {
	if err == nil {
		return nil
	}
	return m.mapErr(err)
}

func (m errorMapper) CanDelete() bool { return CanDelete(m.Store) }

func (m errorMapper) ForOperation() Store {
	return errorMapper{Store: Operation(m.Store), mapErr: m.mapErr}
}

func (m errorMapper) Publish(ctx context.Context, o Object) error {
	return m.wrap(m.Store.Publish(ctx, o))
}

func (m errorMapper) FetchHead(ctx context.Context, kind Kind, rev digest.Digest) ([]byte, error) {
	head, err := m.Store.FetchHead(ctx, kind, rev)
	return head, m.wrap(err)
}

func (m errorMapper) Discover(ctx context.Context, kind Kind) ([]digest.Digest, error) {
	revs, err := m.Store.Discover(ctx, kind)
	return revs, m.wrap(err)
}

func (m errorMapper) Delete(ctx context.Context, kind Kind, rev digest.Digest) error {
	return m.wrap(m.Store.Delete(ctx, kind, rev))
}

func (m errorMapper) PrefersParallelReads() bool { return PrefersParallelReads(m.Store) }

func (m errorMapper) UsesArtifactGraph() bool { return ArtifactGraph(m.Store) }

func (m errorMapper) IndexArtifactManifest(manifest, commit digest.Digest) {
	if index, ok := m.Store.(interface {
		IndexArtifactManifest(manifest, commit digest.Digest)
	}); ok {
		index.IndexArtifactManifest(manifest, commit)
	}
}

func (m errorMapper) NoteArtifactRoot(kind Kind, rev digest.Digest) {
	NoteArtifactRoot(m.Store, kind, rev)
}

func (m errorMapper) IndexArtifactRoot(ctx context.Context, kind Kind, rev digest.Digest) error {
	return m.wrap(IndexArtifactRoot(ctx, m.Store, kind, rev))
}

func (m errorMapper) Present(ctx context.Context, kind Kind, rev digest.Digest) (bool, error) {
	ok, err := Present(ctx, m.Store, kind, rev)
	return ok, m.wrap(err)
}
