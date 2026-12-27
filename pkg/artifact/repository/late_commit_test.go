package repository

import (
	"crypto/sha512"
	"slices"
	"testing"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/storage/storagetest"
)

// After a removal, an earlier-epoch Commit stays offered for recovery when its
// author may still write, and is left out when its author was removed.
func TestEarlierEpochCommitsNeedAWriter(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	store := storagetest.NewMemory()
	owner, key, signer := cutDevice(t, 0)
	repo, err := Initialize(ctx, store, artifact.ID{1}, artifact.ID{2}, signer, owner.Recipient)
	if err != nil {
		t.Fatal(err)
	}
	writer, writerKey, writerSigner := cutDevice(t, 1)
	removed, removedKey, removedSigner := cutDevice(t, 2)
	for _, p := range []*Principal{&writer, &removed} {
		if _, err := cutWorkspace(t, ctx, repo, owner.Device, key.Identity).Admit(ctx, signer, key.Identity, p); err != nil {
			t.Fatal(err)
		}
	}
	// Both open the workspace before the removal and publish against it after.
	stale := map[artifact.Digest]*Workspace{
		writer.Device:  cutWorkspace(t, ctx, repo, writer.Device, writerKey.Identity),
		removed.Device: cutWorkspace(t, ctx, repo, removed.Device, removedKey.Identity),
	}
	if _, err := cutWorkspace(t, ctx, repo, owner.Device, key.Identity).Remove(ctx, signer, key.Identity, removed.Device); err != nil {
		t.Fatal(err)
	}
	late := map[artifact.Digest]artifact.Digest{}
	for device, w := range stale {
		sign := writerSigner
		if device == removed.Device {
			sign = removedSigner
		}
		edits := []artifact.Change{{Artifact: artifact.ID{byte(len(late) + 8)}, Observed: []artifact.Version{}, Value: inline([]byte("A=1\n"))}}
		pub, err := w.epoch.Prepare(ctx, store, w.ControlID(), sign, &artifact.Changes{Kind: artifact.ChangesKind, Edits: edits})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := pub.Publish(ctx, store); err != nil {
			t.Fatal(err)
		}
		late[device] = artifact.Digest(sha512.Sum384(pub.Commit))
	}
	outside := cutWorkspace(t, ctx, repo, owner.Device, key.Identity).OutsideCut()
	if !slices.Contains(outside, late[writer.Device]) {
		t.Error("a current writer's earlier-epoch Commit is not offered for recovery")
	}
	if slices.Contains(outside, late[removed.Device]) {
		t.Error("the removed device's earlier-epoch Commit is offered for recovery")
	}
}
