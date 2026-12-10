package artifact

import (
	"bytes"
	"io"
	"testing"

	"github.com/enbu-net/enbu/pkg/storage"
	"github.com/enbu-net/enbu/pkg/storage/storagetest"
)

func TestRekeyPreservesCandidates(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	s := storagetest.NewMemory()
	old, next := testEpoch(t), testEpoch(t)
	next.Keys = Digest{42}
	secret := []byte("value at admission")
	source, err := old.StoreBlob(ctx, s, bytes.NewReader(secret))
	if err != nil {
		t.Fatal(err)
	}
	a := inline(nil)
	a.Material = Material{Blob: source}
	version := Version{Commit: Digest{3}, Artifact: ID{4}}
	candidate := Candidate{Version: version, Value: a}
	got, err := old.RekeyCandidate(ctx, s, next, &candidate)
	if err != nil || got.Version != version || got.Value.Material.Blob.Manifest == source.Manifest {
		t.Fatal("rekey", err)
	}
	var dst bytes.Buffer
	if err := next.LoadBlob(ctx, s, got.Value.Material.Blob, &dst); err != nil || !bytes.Equal(dst.Bytes(), secret) {
		t.Fatal(err)
	}
	if err := old.LoadBlob(ctx, s, got.Value.Material.Blob, io.Discard); err == nil {
		t.Fatal("removed reader opened epoch")
	}
	if err := next.LoadBlob(ctx, s, source, io.Discard); err == nil {
		t.Fatal("new reader opened previous epoch")
	}
	if err := s.Delete(ctx, storage.ArtifactManifest, "", address(source.Manifest)); err != nil {
		t.Fatal(err)
	}
	if got, err := old.RekeyCandidate(ctx, s, next, &candidate); err == nil || got != nil {
		t.Fatal("prepared unavailable material")
	}
	candidate.Value = nil
	got, err = old.RekeyCandidate(ctx, s, next, &candidate)
	if err != nil || got.Value != nil || got.Version != version {
		t.Fatal("lost tombstone", err)
	}
}
