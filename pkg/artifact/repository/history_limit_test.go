package repository

import (
	"encoding/binary"
	"errors"
	"testing"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/storage"
	"github.com/enbu-net/enbu/pkg/storage/storagetest"
)

// acceptUpdates applies n successive updates of one Artifact to w, as if
// accepted from storage: each supersedes the last, yet each keeps a receipt.
func acceptUpdates(t *testing.T, w *Workspace, n int) {
	t.Helper()
	acceptUpdatesFrom(t, w, 0, n)
}

// acceptUpdatesFrom continues acceptUpdates after the first done updates.
func acceptUpdatesFrom(t *testing.T, w *Workspace, done, n int) {
	t.Helper()
	observed := []artifact.Version{}
	if done > 0 {
		var last artifact.Digest
		binary.BigEndian.PutUint64(last[:], uint64(done))
		observed = []artifact.Version{{Commit: last, Artifact: artifact.ID{9}}}
	}
	for i := done; i < done+n; i++ {
		var commit artifact.Digest
		binary.BigEndian.PutUint64(commit[:], uint64(i)+1)
		change := edit(9, inline([]byte("v")))
		change.Observed = observed
		if err := w.register.ApplyVerified(commit, &artifact.Changes{Kind: artifact.ChangesKind, Edits: []artifact.Change{change}}); err != nil {
			t.Fatal(i, err)
		}
		observed = []artifact.Version{{Commit: commit, Artifact: change.Artifact}}
	}
}

// Receipts only grow. Local writes stop while a cut still fits, so an
// administrator can still remove a device, and a cut that cannot fit fails
// before it publishes anything.
func TestReceiptLimitKeepsRemovalPossible(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	store := storagetest.NewMemory()
	owner, key, signer := cutDevice(t, 0)
	repo, err := Initialize(ctx, store, artifact.ID{1}, artifact.ID{2}, signer, owner.Recipient)
	if err != nil {
		t.Fatal(err)
	}
	other, _, _ := cutDevice(t, 1)
	w := cutWorkspace(t, ctx, repo, owner.Device, key.Identity)
	acceptUpdates(t, w, MaxReceipts-receiptReserve)
	if w.Receipts() != MaxReceipts-receiptReserve {
		t.Fatalf("receipts = %d", w.Receipts())
	}
	if _, err := w.StageEdit(ctx, store, signer, []artifact.Change{edit(1, inline([]byte("x")))}); !errors.Is(err, ErrHistoryFull) {
		t.Fatalf("write into the reserve: %v", err)
	}
	// A cut carries exactly the accepted receipts, so it fits at the limit.
	acceptUpdatesFrom(t, w, MaxReceipts-receiptReserve, receiptReserve)
	if _, err := w.Admit(ctx, signer, key.Identity, &other); err != nil {
		t.Fatalf("cut at exactly MaxReceipts: %v", err)
	}

	w = cutWorkspace(t, ctx, repo, owner.Device, key.Identity)
	acceptUpdates(t, w, MaxReceipts+1)
	before, err := store.Discover(ctx, storage.ArtifactKeys)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.Remove(ctx, signer, key.Identity, other.Device); !errors.Is(err, ErrHistoryFull) {
		t.Fatalf("cut over the limit: %v", err)
	}
	after, err := store.Discover(ctx, storage.ArtifactKeys)
	if err != nil || len(after) != len(before) {
		t.Fatalf("published Keys before refusing: %d -> %d, %v", len(before), len(after), err)
	}
}

// An edit staged while there was room is checked again when it is resent.
func TestReceiptLimitAppliesToResentEdits(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	remote, spool := storagetest.NewMemory(), storagetest.NewMemory()
	owner, key, signer := cutDevice(t, 0)
	repo, err := Initialize(ctx, remote, artifact.ID{1}, artifact.ID{2}, signer, owner.Recipient)
	if err != nil {
		t.Fatal(err)
	}
	w := cutWorkspace(t, ctx, repo, owner.Device, key.Identity)
	id, err := w.StageEdit(ctx, spool, signer, []artifact.Change{edit(1, inline([]byte("x")))})
	if err != nil {
		t.Fatal(err)
	}
	acceptUpdates(t, w, MaxReceipts-receiptReserve)
	if err := w.SendStaged(ctx, spool, id, signer.Public()); !errors.Is(err, ErrHistoryFull) {
		t.Fatalf("resent into the reserve: %v", err)
	}
	if sent, err := remote.Discover(ctx, storage.ArtifactCommit); err != nil || len(sent) != 0 {
		t.Fatalf("published %d Commits, %v", len(sent), err)
	}
}
