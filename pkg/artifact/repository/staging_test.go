package repository

import (
	"bytes"
	"errors"
	"testing"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/storage"
	"github.com/enbu-net/enbu/pkg/storage/storagetest"
)

func TestSendStagedOnlyPublishesVerifiedDependencies(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	remote, spool := storagetest.NewMemory(), storagetest.NewMemory()
	owner, key, signer := cutDevice(t, 0)
	repo, err := Initialize(ctx, remote, artifact.ID{1}, artifact.ID{2}, signer, owner.Recipient)
	if err != nil {
		t.Fatal(err)
	}
	w := cutWorkspace(t, ctx, repo, owner.Device, key.Identity)
	var id artifact.Digest
	for _, b := range []byte{1, 2} {
		v := inline(nil)
		v.Material, err = w.Stage(ctx, spool, bytes.NewReader(bytes.Repeat([]byte{b}, artifact.MaxInlineBytes+1)))
		if err != nil {
			t.Fatal(err)
		}
		id, err = w.StageEdit(ctx, spool, signer, []artifact.Change{edit(b, v)})
		if err != nil {
			t.Fatal(err)
		}
	}
	_, _, other := cutDevice(t, 1)
	if err := w.SendStaged(ctx, spool, id, other.Public()); !errors.Is(err, artifact.ErrAuthority) {
		t.Fatal(err)
	}
	checkCount := func(want int) {
		t.Helper()
		for _, kind := range []storage.Kind{storage.ArtifactCommit, storage.ArtifactChanges, storage.ArtifactManifest, storage.ArtifactChunk} {
			found, err := remote.Discover(ctx, kind, "")
			if err != nil || len(found) != want {
				t.Fatalf("kind %s got %d, want %d, error %v", kind, len(found), want, err)
			}
		}
	}
	checkCount(0)
	if err := w.SendStaged(ctx, spool, id, signer.Public()); err != nil {
		t.Fatal(err)
	}
	checkCount(1)
	w = cutWorkspace(t, ctx, repo, owner.Device, key.Identity)
	var contents bytes.Buffer
	if err := w.Read(ctx, artifact.Version{Commit: id, Artifact: artifact.ID{2}}, &contents); err != nil || !bytes.Equal(contents.Bytes(), bytes.Repeat([]byte{2}, artifact.MaxInlineBytes+1)) {
		t.Fatal(err)
	}
}

func TestStageEditSpillPreservesInput(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	remote, spool := storagetest.NewMemory(), storagetest.NewMemory()
	owner, key, signer := cutDevice(t, 0)
	repo, err := Initialize(ctx, remote, artifact.ID{1}, artifact.ID{2}, signer, owner.Recipient)
	if err != nil {
		t.Fatal(err)
	}
	w := cutWorkspace(t, ctx, repo, owner.Device, key.Identity)
	edits := make([]artifact.Change, artifact.MaxFrameBytes/artifact.MaxInlineBytes)
	data := bytes.Repeat([]byte{9}, artifact.MaxInlineBytes)
	for i := range edits {
		edits[i] = edit(byte(i+1), inline(data))
	}
	if _, err := w.StageEdit(ctx, spool, signer, edits); err != nil {
		t.Fatal(err)
	}
	if objs, err := spool.Discover(ctx, storage.ArtifactManifest, ""); err != nil || len(objs) == 0 {
		t.Fatalf("expected a spilled material, got %v %v", objs, err)
	}
	for i := range edits {
		if edits[i].Value.Material.Inline == nil {
			t.Fatalf("input edit %d was modified", i)
		}
	}
}

func TestPreviewCannotStageOrPublish(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	remote, spool := storagetest.NewMemory(), storagetest.NewMemory()
	owner, key, signer := cutDevice(t, 0)
	repo, err := Initialize(ctx, remote, artifact.ID{1}, artifact.ID{2}, signer, owner.Recipient)
	if err != nil {
		t.Fatal(err)
	}
	w := cutWorkspace(t, ctx, repo, owner.Device, key.Identity)
	preview, _, err := repo.Load(ctx, w.controls, w.epoch, LoadOptions{Preview: true})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := preview.Stage(ctx, spool, bytes.NewReader(nil)); !errors.Is(err, artifact.ErrDependency) {
		t.Fatal(err)
	}
	if _, err := preview.StageEdit(ctx, spool, signer, nil); !errors.Is(err, artifact.ErrDependency) {
		t.Fatal(err)
	}
	if err := preview.SendStaged(ctx, spool, artifact.Digest{}, signer.Public()); !errors.Is(err, artifact.ErrDependency) {
		t.Fatal(err)
	}
}
