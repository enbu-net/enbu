package repository

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"testing"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/signing"
	"github.com/enbu-net/enbu/pkg/storage"
	"github.com/enbu-net/enbu/pkg/storage/storagetest"
	"github.com/opencontainers/go-digest"
)

func TestArchivedHistoryOmitsOnlyMissingOrUnauthorizedVersions(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		cause error
		omit  bool
	}{
		{storage.ErrNotFound, true},
		{artifact.ErrAuthority, true},
		{storage.ErrCorrupt, false},
		{artifact.ErrInvalid, false},
		{signing.ErrInvalidSignature, false},
		{context.Canceled, false},
	} {
		if got := archivedHistoryUnavailable(fmt.Errorf("read archived version: %w", tc.cause)); got != tc.omit {
			t.Errorf("%v: omit = %v, want %v", tc.cause, got, tc.omit)
		}
	}
}

func TestHistoryMarksLiveTombstoneAndOmitsUnavailableArchive(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	store := storagetest.NewMemory()
	founder, key, signer := cutDevice(t, 1)
	id := artifact.ID{7}
	repo, err := Initialize(ctx, store, artifact.ID{1}, artifact.ID{2}, signer, founder.Recipient)
	if err != nil {
		t.Fatal(err)
	}
	w := cutWorkspace(t, ctx, repo, founder.Device, key.Identity)
	value := inline([]byte("demo value"))
	prior, err := w.StageEdit(ctx, store, signer, []artifact.Change{edit(id[0], value)})
	if err != nil {
		t.Fatal(err)
	}
	w = cutWorkspace(t, ctx, repo, founder.Device, key.Identity)
	deletion := edit(id[0], nil)
	deletion.Observed = append(deletion.Observed, artifact.Version{Artifact: id, Commit: prior})
	tombstone, err := w.StageEdit(ctx, store, signer, []artifact.Change{deletion})
	if err != nil {
		t.Fatal(err)
	}
	w = cutWorkspace(t, ctx, repo, founder.Device, key.Identity)
	rows, err := w.History(ctx, id, founder.Device, key.Identity)
	want := HistoryEntry{Commit: tombstone, Current: true, Deleted: true}
	old := HistoryEntry{Commit: prior, Name: value.Metadata.Name}
	if err != nil || len(rows) != 2 || !slices.Contains(rows, want) || !slices.Contains(rows, old) {
		t.Fatal(rows, err)
	}

	// A storage integrity failure must not look like an ordinary prune.
	repo.Store = storagetest.Wrap(store, storagetest.Hooks{
		FetchHead: func(ctx context.Context, next storage.Store, kind storage.Kind, rev digest.Digest) ([]byte, error) {
			if kind == storage.ArtifactCommit && rev == address(prior) {
				return nil, storage.ErrCorrupt
			}
			return next.FetchHead(ctx, kind, rev)
		},
	})
	if _, err := w.History(ctx, id, founder.Device, key.Identity); !errors.Is(err, storage.ErrCorrupt) {
		t.Fatal("expected an explicit integrity error", err)
	}
	repo.Store = store

	control, err := w.PreparePrune(ctx, signer, key.Identity)
	if err != nil {
		t.Fatal(err)
	}
	w = cutWorkspace(t, ctx, repo, founder.Device, key.Identity)
	if _, err := w.PruneAt(ctx, signer.Public(), key.Identity, control); err != nil {
		t.Fatal(err)
	}
	w = cutWorkspace(t, ctx, repo, founder.Device, key.Identity)
	rows, err = w.History(ctx, id, founder.Device, key.Identity)
	if err != nil || !slices.Equal(rows, []HistoryEntry{want}) {
		t.Fatal(rows, err)
	}
}
