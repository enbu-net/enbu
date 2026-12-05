package storage

import (
	"context"
	"io"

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

func (m errorMapper) FetchHead(ctx context.Context, kind Kind, scope string, rev digest.Digest) ([]byte, error) {
	head, err := m.Store.FetchHead(ctx, kind, scope, rev)
	return head, m.wrap(err)
}

func (m errorMapper) OpenPayload(ctx context.Context, kind Kind, scope string, rev digest.Digest) (io.ReadCloser, error) {
	payload, err := m.Store.OpenPayload(ctx, kind, scope, rev)
	return payload, m.wrap(err)
}

func (m errorMapper) Discover(ctx context.Context, kind Kind, scope string) ([]digest.Digest, error) {
	revs, err := m.Store.Discover(ctx, kind, scope)
	return revs, m.wrap(err)
}

func (m errorMapper) DiscoverRequests(ctx context.Context) ([]RequestRef, error) {
	refs, err := m.Store.DiscoverRequests(ctx)
	return refs, m.wrap(err)
}

func (m errorMapper) Scopes(ctx context.Context) ([]string, error) {
	scopes, err := m.Store.Scopes(ctx)
	return scopes, m.wrap(err)
}

func (m errorMapper) Delete(ctx context.Context, kind Kind, scope string, rev digest.Digest) error {
	return m.wrap(m.Store.Delete(ctx, kind, scope, rev))
}
