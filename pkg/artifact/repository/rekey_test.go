package repository

import (
	"bytes"
	"io"
	"testing"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/storage"
	"github.com/enbu-net/enbu/pkg/storage/storagetest"
)

func TestRekeyPreservesCandidates(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	s := storagetest.NewMemory()
	old, next := testEpoch(t), testEpoch(t)
	next.Keys = artifact.Digest{42}
	secret := []byte("value at admission")
	source, err := old.StoreBlob(ctx, s, bytes.NewReader(secret))
	if err != nil {
		t.Fatal(err)
	}
	a := inline(nil)
	a.Material = artifact.Material{Blob: source}
	version := artifact.Version{Commit: artifact.Digest{3}, Artifact: artifact.ID{4}}
	candidate := artifact.Candidate{Version: version, Value: a}
	stage := storagetest.NewMemory()
	got, err := old.rekeyCandidate(ctx, s, stage, next, &candidate)
	if err != nil || got.Version != version || got.Value.Material.Blob.Manifest == source.Manifest {
		t.Fatal("rekey", err)
	}
	var dst bytes.Buffer
	if err := next.LoadBlob(ctx, stage, got.Value.Material.Blob, &dst); err != nil || !bytes.Equal(dst.Bytes(), secret) {
		t.Fatal(err)
	}
	if err := next.LoadBlob(ctx, s, got.Value.Material.Blob, io.Discard); err == nil {
		t.Fatal("preparation published the rekeyed candidate")
	}
	if err := old.LoadBlob(ctx, stage, got.Value.Material.Blob, io.Discard); err == nil {
		t.Fatal("removed reader opened epoch")
	}
	if err := next.LoadBlob(ctx, s, source, io.Discard); err == nil {
		t.Fatal("new reader opened previous epoch")
	}
	if err := s.Delete(ctx, storage.ArtifactManifest, "", address(source.Manifest)); err != nil {
		t.Fatal(err)
	}
	if got, err := old.rekeyCandidate(ctx, s, stage, next, &candidate); err == nil || got != nil {
		t.Fatal("prepared unavailable material")
	}
	candidate.Value = nil
	got, err = old.rekeyCandidate(ctx, s, s, next, &candidate)
	if err != nil || got.Value != nil || got.Version != version {
		t.Fatal("lost tombstone", err)
	}
}
