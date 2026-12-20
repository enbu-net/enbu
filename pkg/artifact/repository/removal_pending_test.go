package repository

import (
	"context"
	"crypto/sha512"
	"errors"
	"slices"
	"testing"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/storage"
	"github.com/enbu-net/enbu/pkg/storage/storagetest"
)

// A writer can leave a Commit pending for good: it observes a version that
// never existed, or its changes are absent. That must not stop an
// administrator from removing the writer's device, while other cuts still
// wait for pending Commits.
func TestRemovalDoesNotWaitForPendingCommits(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name    string
		publish func(t *testing.T, ctx context.Context, store storage.Store, w *Workspace, p *Publication) storage.Store
	}{
		{"phantom parent", func(t *testing.T, ctx context.Context, store storage.Store, _ *Workspace, p *Publication) storage.Store {
			if _, err := p.Publish(ctx, store); err != nil {
				t.Fatal(err)
			}
			return store
		}},
		{"absent changes", func(t *testing.T, ctx context.Context, store storage.Store, _ *Workspace, p *Publication) storage.Store {
			if err := store.Publish(ctx, storage.Object{Kind: storage.ArtifactCommit, Rev: address(artifact.Digest(sha512.Sum384(p.Commit))), Head: p.Commit}); err != nil {
				t.Fatal(err)
			}
			return store
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			ctx := t.Context()
			store := storagetest.NewMemory()
			owner, key, signer := cutDevice(t, 0)
			repo, err := Initialize(ctx, store, artifact.ID{1}, artifact.ID{2}, signer, owner.Recipient)
			if err != nil {
				t.Fatal(err)
			}
			other, otherKey, otherSigner := cutDevice(t, 1)
			joiner, _, _ := cutDevice(t, 2)
			if _, err := cutWorkspace(t, ctx, repo, owner.Device, key.Identity).Admit(ctx, signer, key.Identity, &other); err != nil {
				t.Fatal(err)
			}
			writer := cutWorkspace(t, ctx, repo, other.Device, otherKey.Identity)
			observed := []artifact.Version{}
			if tc.name == "phantom parent" {
				observed = []artifact.Version{{Commit: artifact.Digest{0xee}, Artifact: artifact.ID{7}}}
			}
			edits := []artifact.Change{{Artifact: artifact.ID{7}, Observed: observed, Value: inline([]byte("v"))}}
			pub, err := writer.epoch.Prepare(ctx, store, writer.ControlID(), otherSigner, &artifact.Changes{Kind: artifact.ChangesKind, Edits: edits})
			if err != nil {
				t.Fatal(err)
			}
			tc.publish(t, ctx, store, writer, pub)

			controls, err := repo.OpenControls(ctx, artifact.Digest{})
			if err != nil {
				t.Fatal(err)
			}
			epoch, err := repo.OpenEpoch(ctx, controls, artifact.ID{2}, owner.Device, key.Identity)
			if err != nil {
				t.Fatal(err)
			}
			w, pending, err := repo.OpenWorkspace(ctx, controls, epoch)
			if err != nil || len(pending) != 1 {
				t.Fatalf("pending=%d, err=%v", len(pending), err)
			}
			if _, err := w.Admit(ctx, signer, key.Identity, &joiner); !errors.Is(err, artifact.ErrDependency) {
				t.Fatalf("admit with a pending commit: %v", err)
			}
			if _, err := w.Remove(ctx, signer, key.Identity, other.Device); err != nil {
				t.Fatalf("removal waited for a pending commit: %v", err)
			}
			after := cutWorkspace(t, ctx, repo, owner.Device, key.Identity)
			if !slices.Contains(after.OutsideCut(), artifact.Digest(sha512.Sum384(pub.Commit))) {
				t.Fatal("left-out commit not outside the cut")
			}
			if _, err := after.Admit(ctx, signer, key.Identity, &joiner); err != nil {
				t.Fatalf("admit after the removal: %v", err)
			}
		})
	}
}
