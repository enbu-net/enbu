// Package storagetest provides an in-memory Store, fault injection, and the
// contract every storage backend must satisfy.
package storagetest

import (
	"bytes"
	"context"
	"fmt"
	"slices"
	"sync"

	"github.com/enbu-net/enbu/pkg/storage"
	"github.com/opencontainers/go-digest"
)

type Memory struct {
	mu   sync.RWMutex
	objs map[string]storage.Object
}

func NewMemory() *Memory { return &Memory{objs: map[string]storage.Object{}} }

func (m *Memory) Publish(ctx context.Context, o storage.Object) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := storage.ValidateObject(o); err != nil {
		return err
	}
	name, err := storage.Name(o.Kind, o.Rev)
	if err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if old, ok := m.objs[name]; ok {
		if bytes.Equal(old.Head, o.Head) {
			return nil
		}
		return fmt.Errorf("%w: %s already holds different content", storage.ErrCorrupt, name)
	}
	o.Head = bytes.Clone(o.Head)
	m.objs[name] = o
	return nil
}

func (m *Memory) get(kind storage.Kind, rev digest.Digest) (storage.Object, error) {
	name, err := storage.Name(kind, rev)
	if err != nil {
		return storage.Object{}, err
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	o, ok := m.objs[name]
	if !ok {
		return storage.Object{}, storage.ErrNotFound
	}
	return o, nil
}

func (m *Memory) FetchHead(ctx context.Context, kind storage.Kind, rev digest.Digest) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	o, err := m.get(kind, rev)
	if err != nil {
		return nil, err
	}
	return append([]byte(nil), o.Head...), nil
}

func (m *Memory) Discover(ctx context.Context, kind storage.Kind) ([]digest.Digest, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	var revs []digest.Digest
	for _, o := range m.objs {
		if o.Kind == kind {
			if len(revs) >= storage.MaxDiscoveryRefs(kind) {
				return nil, storage.ErrDiscoveryLimit
			}
			revs = append(revs, o.Rev)
		}
	}
	slices.Sort(revs)
	return revs, nil
}

func (m *Memory) Delete(ctx context.Context, kind storage.Kind, rev digest.Digest) error {
	name, err := storage.Name(kind, rev)
	if err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.objs[name]; !ok {
		return storage.ErrNotFound
	}
	delete(m.objs, name)
	return nil
}

// Hooks intercepts a Store to inject failures, stale listings or tampering.
// A nil hook passes the call through.
type Hooks struct {
	Publish   func(ctx context.Context, next storage.Store, o storage.Object) error
	FetchHead func(ctx context.Context, next storage.Store, kind storage.Kind, rev digest.Digest) ([]byte, error)
	Discover  func(ctx context.Context, next storage.Store, kind storage.Kind) ([]digest.Digest, error)
	Delete    func(ctx context.Context, next storage.Store, kind storage.Kind, rev digest.Digest) error
}

type hooked struct {
	storage.Store
	h Hooks
}

func Wrap(s storage.Store, h Hooks) storage.Store { return hooked{s, h} }

func (w hooked) Publish(ctx context.Context, o storage.Object) error {
	if w.h.Publish != nil {
		return w.h.Publish(ctx, w.Store, o)
	}
	return w.Store.Publish(ctx, o)
}

func (w hooked) FetchHead(ctx context.Context, kind storage.Kind, rev digest.Digest) ([]byte, error) {
	if w.h.FetchHead != nil {
		return w.h.FetchHead(ctx, w.Store, kind, rev)
	}
	return w.Store.FetchHead(ctx, kind, rev)
}

func (w hooked) Discover(ctx context.Context, kind storage.Kind) ([]digest.Digest, error) {
	if w.h.Discover != nil {
		return w.h.Discover(ctx, w.Store, kind)
	}
	return w.Store.Discover(ctx, kind)
}

func (w hooked) CanDelete() bool { return storage.CanDelete(w.Store) }

func (w hooked) Delete(ctx context.Context, kind storage.Kind, rev digest.Digest) error {
	if w.h.Delete != nil {
		return w.h.Delete(ctx, w.Store, kind, rev)
	}
	return w.Store.Delete(ctx, kind, rev)
}
