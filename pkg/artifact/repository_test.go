package artifact

import (
	"bytes"
	"errors"
	"testing"

	"github.com/enbu-net/enbu/pkg/policy"
	"github.com/enbu-net/enbu/pkg/signing"
	"github.com/enbu-net/enbu/pkg/storage"
	"github.com/enbu-net/enbu/pkg/storage/storagetest"
)

func TestWorkspaceThroughImmutableStore(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	store := storagetest.NewMemory()
	signer, err := signing.NewSoftwareSigner(make([]byte, signing.SoftwareSeedSize))
	if err != nil {
		t.Fatal(err)
	}
	defer signer.Close()
	workspace, scope := ID{1}, ID{2}
	device, err := authorID(signer.Public())
	if err != nil {
		t.Fatal(err)
	}
	reader, ageKey := testReader(t, device)
	repo, err := Initialize(ctx, store, workspace, scope, signer, reader.Recipient)
	if err != nil {
		t.Fatal(err)
	}
	controls, err := repo.OpenControls(ctx, Digest{})
	if err != nil {
		t.Fatal(err)
	}
	epoch, err := repo.OpenEpoch(ctx, controls, scope, device, ageKey.Identity)
	if err != nil {
		t.Fatal(err)
	}
	w, pending, err := repo.OpenWorkspace(ctx, controls, epoch)
	if err != nil || len(pending) != 0 {
		t.Fatal(pending, err)
	}
	content := bytes.Repeat([]byte{7}, MaxInlineBytes+1)
	material, err := w.StageMaterial(ctx, bytes.NewReader(content))
	if err != nil {
		t.Fatal(err)
	}
	value := inline(nil)
	value.Material = material
	pub, err := w.PrepareEdit(ctx, signer, []Change{edit(1, value)})
	if err != nil {
		t.Fatal(err)
	}
	id, err := pub.Publish(ctx, store)
	if err != nil {
		t.Fatal(err)
	}
	w, pending, err = repo.OpenWorkspace(ctx, controls, epoch)
	if err != nil || len(pending) != 0 || len(w.Query()) != 1 {
		t.Fatal(pending, err)
	}
	var restored bytes.Buffer
	if err := w.Read(ctx, Version{Commit: id, Artifact: ID{1}}, &restored); err != nil || !bytes.Equal(content, restored.Bytes()) {
		t.Fatal(err)
	}
}

func TestControlRequiresParentAuthorityAndEpochCut(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	store := storagetest.NewMemory()
	manager, err := signing.NewSoftwareSigner(make([]byte, signing.SoftwareSeedSize))
	if err != nil {
		t.Fatal(err)
	}
	defer manager.Close()
	seed := make([]byte, signing.SoftwareSeedSize)
	seed[0] = 1
	outsider, err := signing.NewSoftwareSigner(seed)
	if err != nil {
		t.Fatal(err)
	}
	defer outsider.Close()
	reader, key := testReader(t, Digest{})
	repo, err := Initialize(ctx, store, ID{1}, ID{2}, manager, reader.Recipient)
	if err != nil {
		t.Fatal(err)
	}
	controls, err := repo.OpenControls(ctx, Digest{})
	if err != nil {
		t.Fatal(err)
	}
	root := controls.Head
	child := root.control
	child.Parents = []Digest{root.id}
	child.Policy = append(policy.DefaultSource(), '\n')
	fake, id, err := child.Sign(outsider)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := VerifyControl(ctx, fake, id, repo.Genesis, []*VerifiedControl{root}); !errors.Is(err, ErrAuthority) {
		t.Fatal(err)
	}
	genuine, id, err := child.Sign(manager)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := VerifyControl(ctx, genuine, id, repo.Genesis, []*VerifiedControl{root}); err != nil {
		t.Fatal(err)
	}
	child.Bindings = child.Bindings[:1]
	genuine, id, err = child.Sign(manager)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := VerifyControl(ctx, genuine, id, repo.Genesis, []*VerifiedControl{root}); err == nil {
		t.Fatal("removed readers without cutting the epoch")
	}
	keyID := root.control.Author
	epoch, err := repo.OpenEpoch(ctx, controls, ID{2}, keyID, key.Identity)
	if err != nil {
		t.Fatal(err)
	}
	c := Checkpoint{Parents: []Digest{root.id}}
	if err := epoch.PrepareCut(ctx, store, &c, nil, nil); err != nil {
		t.Fatal(err)
	}
	frame, cut, err := c.Sign(manager)
	if err != nil {
		t.Fatal(err)
	}
	check, err := VerifyCheckpoint(frame, cut, manager.Public())
	if err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := epoch.ReadCut(ctx, store, check, new(Register)); err != nil {
		t.Fatal(err)
	}
	if err := store.Delete(ctx, storage.ArtifactInventory, "", address(c.Inventory)); err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := epoch.ReadCut(ctx, store, check, new(Register)); !errors.Is(err, storage.ErrNotFound) {
		t.Fatal(err)
	}
}
