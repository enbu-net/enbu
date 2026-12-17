package repository

import (
	"bytes"
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/storage"
	"github.com/enbu-net/enbu/pkg/storage/storagetest"
	"github.com/opencontainers/go-digest"
)

func TestMembershipWaitsForPendingCommit(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	store := storagetest.NewMemory()
	founder, founderKey, signer := cutDevice(t, 1)
	joiner, joinerKey, _ := cutDevice(t, 2)
	repo, err := Initialize(ctx, store, artifact.ID{1}, artifact.ID{2}, signer, founder.Recipient)
	if err != nil {
		t.Fatal(err)
	}
	w := cutWorkspace(t, ctx, repo, founder.Device, founderKey.Identity)
	body := []byte("a saved team file")
	commit, err := w.StageEdit(ctx, store, signer, []artifact.Change{edit(1, inline(body))})
	if err != nil {
		t.Fatal(err)
	}
	_, header, err := w.verifiedHeader(ctx, store, commit)
	if err != nil {
		t.Fatal(err)
	}
	repo.Store = storagetest.Wrap(store, storagetest.Hooks{
		FetchHead: func(ctx context.Context, next storage.Store, kind storage.Kind, id digest.Digest) ([]byte, error) {
			if kind == storage.ArtifactChanges && id == address(header.Payload) {
				return nil, storage.ErrNotFound
			}
			return next.FetchHead(ctx, kind, id)
		},
	})
	partial, pending, err := repo.OpenWorkspace(ctx, w.controls, w.epoch)
	if err != nil || !slices.Equal(pending, []artifact.Digest{commit}) {
		t.Fatalf("open with unavailable material: pending=%d, err=%v", len(pending), err)
	}
	repo.ControlStage = storagetest.Wrap(storagetest.NewMemory(), storagetest.Hooks{
		Publish: func(_ context.Context, _ storage.Store, o storage.Object) error {
			t.Errorf("incomplete view attempted to stage %v", o.Kind)
			return errors.New("unexpected staging write")
		},
	})
	if _, err := partial.Admit(ctx, signer, founderKey.Identity, &joiner); !errors.Is(err, artifact.ErrDependency) {
		t.Fatalf("admit with a pending commit: %v", err)
	}

	repo.Store, repo.ControlStage = store, nil
	w = cutWorkspace(t, ctx, repo, founder.Device, founderKey.Identity)
	if _, err := w.Admit(ctx, signer, founderKey.Identity, &joiner); err != nil {
		t.Fatal(err)
	}
	joined := cutWorkspace(t, ctx, repo, joiner.Device, joinerKey.Identity)
	var dst bytes.Buffer
	if err := joined.Read(ctx, artifact.Version{Commit: commit, Artifact: artifact.ID{1}}, &dst); err != nil || !bytes.Equal(dst.Bytes(), body) {
		t.Fatalf("admit after retry did not retain the saved file: %v", err)
	}
}
