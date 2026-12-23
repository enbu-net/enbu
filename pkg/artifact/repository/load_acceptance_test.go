package repository

import (
	"context"
	"errors"
	"io"
	"slices"
	"testing"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/storage"
	"github.com/enbu-net/enbu/pkg/storage/storagetest"
	"github.com/opencontainers/go-digest"
)

func TestSealedObjectIsReadableOnlyInItsOwnEpoch(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	store := storagetest.NewMemory()
	sender, other := testEpoch(t), testEpoch(t)
	changes := artifact.Changes{Kind: artifact.ChangesKind, Edits: []artifact.Change{edit(1, nil)}}
	id, err := sender.put(ctx, store, storage.ArtifactChanges, &changes)
	if err != nil {
		t.Fatal(err)
	}
	var result artifact.Changes
	if err := sender.get(ctx, store, storage.ArtifactChanges, id, &result); err != nil {
		t.Fatal(err)
	}
	if err := other.get(ctx, store, storage.ArtifactChanges, id, &result); !errors.Is(err, artifact.ErrInvalid) {
		t.Fatal("expected invalid object, not an unavailable store", err)
	}
}

type deferredObject struct {
	storage.Store
	rev digest.Digest
	err error
}

func (s deferredObject) FetchHead(ctx context.Context, kind storage.Kind, rev digest.Digest) ([]byte, error) {
	if s.rev == rev {
		return nil, s.err
	}
	return s.Store.FetchHead(ctx, kind, rev)
}

func TestLoadDistinguishesInvalidPendingAndFailedReads(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	store := storagetest.NewMemory()
	p, key, signer := cutDevice(t, 1)
	repo, err := Initialize(ctx, store, artifact.ID{1}, artifact.ID{2}, signer, p.Recipient)
	if err != nil {
		t.Fatal(err)
	}
	w := cutWorkspace(t, ctx, repo, p.Device, key.Identity)
	prepare := func(n byte) (*Publication, artifact.Digest) {
		t.Helper()
		changes := artifact.Changes{Kind: artifact.ChangesKind, Edits: []artifact.Change{edit(n, inline([]byte{n}))}}
		pub, err := w.epoch.Prepare(ctx, store, repo.Genesis, signer, &changes)
		if err != nil {
			t.Fatal(err)
		}
		id, err := pub.Publish(ctx, store)
		if err != nil {
			t.Fatal(err)
		}
		return pub, id
	}
	_, first := prepare(1)
	pub, second := prepare(2)
	for _, cause := range []error{artifact.ErrInvalid, storage.ErrNotFound, io.ErrUnexpectedEOF, context.DeadlineExceeded} {
		repo.Store = deferredObject{store, storage.Sum(pub.Payload), cause}
		view, pending, err := repo.OpenWorkspace(ctx, w.controls, w.epoch)
		if err != nil || !view.current[first] || view.current[second] {
			t.Fatal("independent commit must remain visible", cause, err)
		}
		var want []artifact.Digest
		if errors.Is(cause, storage.ErrNotFound) || errors.Is(cause, io.ErrUnexpectedEOF) || errors.Is(cause, context.DeadlineExceeded) {
			want = []artifact.Digest{second}
		}
		if !slices.Equal(pending, want) {
			t.Fatal(cause, pending)
		}
	}
	for _, cause := range []error{storage.ErrCorrupt, storage.ErrTooLarge, storage.ErrDiscoveryLimit} {
		repo.Store = deferredObject{store, storage.Sum(pub.Payload), cause}
		if view, pending, err := repo.OpenWorkspace(ctx, w.controls, w.epoch); !errors.Is(err, cause) || view != nil || pending != nil {
			t.Fatal("a storage read failure must not return a partial view", cause, err)
		}
	}
	repo.Store = store
	view, pending, err := repo.OpenWorkspace(ctx, w.controls, w.epoch)
	if err != nil || len(pending) != 0 || !view.current[first] || !view.current[second] {
		t.Fatal("restored listing should replay both commits", err)
	}
}
