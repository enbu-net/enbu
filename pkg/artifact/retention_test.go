package artifact

import (
	"bytes"
	"errors"
	"testing"

	"github.com/enbu-net/enbu/pkg/storage"
	"github.com/enbu-net/enbu/pkg/storage/storagetest"
)

func TestPruneKeepsBaseline(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	store := storagetest.NewMemory()
	owner, key, signer := cutDevice(t, 0)
	repo, err := Initialize(ctx, store, ID{1}, ID{2}, signer, owner.Recipient)
	if err != nil {
		t.Fatal(err)
	}
	workspace := cutWorkspace(t, ctx, repo, owner.Device, key.Identity)
	material, err := workspace.StageMaterial(ctx, bytes.NewReader(bytes.Repeat([]byte{3}, MaxInlineBytes+1)))
	if err != nil {
		t.Fatal(err)
	}
	value := inline(nil)
	value.Material = material
	p, err := workspace.PrepareEdit(ctx, signer, []Change{edit(1, value)})
	if err != nil {
		t.Fatal(err)
	}
	id, err := p.Publish(ctx, store)
	if err != nil {
		t.Fatal(err)
	}
	workspace = cutWorkspace(t, ctx, repo, owner.Device, key.Identity)
	if _, err := workspace.PreparePrune(ctx, signer, key.Identity); err != nil {
		t.Fatal(err)
	}
	if _, err := store.FetchHead(ctx, storage.ArtifactCommit, "", address(id)); err != nil {
		t.Fatal(err)
	}
	workspace = cutWorkspace(t, ctx, repo, owner.Device, key.Identity)
	if n, err := workspace.Prune(ctx, signer.Public()); err != nil || n != 4 {
		t.Fatal(n, err)
	}
	if _, err := store.FetchHead(ctx, storage.ArtifactCommit, "", address(id)); !errors.Is(err, storage.ErrNotFound) {
		t.Fatal(err)
	}
	workspace = cutWorkspace(t, ctx, repo, owner.Device, key.Identity)
	var restored bytes.Buffer
	if err := workspace.Read(ctx, Version{Commit: id, Artifact: ID{1}}, &restored); err != nil || restored.Len() != MaxInlineBytes+1 {
		t.Fatal(err)
	}
	if _, err := workspace.Prune(ctx, signer.Public()); err != nil {
		t.Fatal(err)
	}
}
