package repository

import (
	"bytes"
	"crypto/sha512"
	"errors"
	"io"
	"testing"

	"github.com/enbu-net/enbu/pkg/age"
	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/storage"
	"github.com/enbu-net/enbu/pkg/storage/storagetest"
)

func testEpoch(t *testing.T) *Epoch {
	t.Helper()
	keys, err := age.GenerateKeyPair()
	if err != nil {
		t.Fatal(err)
	}
	return &Epoch{Workspace: artifact.ID{1}, Scope: artifact.ID{2}, Keys: artifact.Digest{3}, Identity: keys.Identity, Recipient: keys.PublicKey}
}

func TestBlobTree(t *testing.T) {
	t.Parallel()
	e := testEpoch(t)
	s := storagetest.NewMemory()
	for _, size := range []int{0, 1, 4, 6, 8, 9, 14, 15, 16, 34, 35, 50} {
		data := bytes.Repeat([]byte{123}, size)
		ref, err := e.storeBlob(t.Context(), s, bytes.NewReader(data), 2, 2)
		if err != nil {
			t.Fatalf("size %d: %v", size, err)
		}
		var dst bytes.Buffer
		if err := e.LoadBlob(t.Context(), s, ref, &dst); err != nil || !bytes.Equal(dst.Bytes(), data) || ref.SHA384 != sha512.Sum384(data) {
			t.Fatalf("size %d round trip: %v", size, err)
		}
	}
}

func TestLargeBlob(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	e := testEpoch(t)
	s := storagetest.NewMemory()
	marker := []byte("secret-plaintext-for-the-artifact")
	data := bytes.Repeat(marker, chunkBytes/len(marker)+16)
	ref, err := e.StoreBlob(ctx, s, bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	var dst bytes.Buffer
	if err := e.LoadBlob(ctx, s, ref, &dst); err != nil || !bytes.Equal(dst.Bytes(), data) {
		t.Fatal("large blob", err)
	}
	chunks, err := s.Discover(ctx, storage.ArtifactChunk, "")
	if err != nil || len(chunks) != 2 {
		t.Fatal(chunks, err)
	}
	for _, rev := range chunks {
		b, err := s.FetchHead(ctx, storage.ArtifactChunk, "", rev)
		if err != nil || bytes.Contains(b, marker) {
			t.Fatal("ciphertext", err)
		}
	}
	wrong := *e
	wrong.Keys = artifact.Digest{9}
	if err := wrong.LoadBlob(ctx, s, ref, io.Discard); !errors.Is(err, artifact.ErrInvalid) {
		t.Fatal(err)
	}
	other := testEpoch(t)
	if err := other.LoadBlob(ctx, s, ref, io.Discard); err == nil {
		t.Fatal("other reader opened data")
	}
	wrongRef := *ref
	wrongRef.Size++
	if err := e.LoadBlob(ctx, s, &wrongRef, io.Discard); !errors.Is(err, artifact.ErrInvalid) {
		t.Fatal(err)
	}
	wrongRef = *ref
	wrongRef.SHA384 = artifact.Digest{}
	if err := e.LoadBlob(ctx, s, &wrongRef, io.Discard); !errors.Is(err, artifact.ErrInvalid) {
		t.Fatal(err)
	}
	if err := s.Delete(ctx, storage.ArtifactChunk, "", chunks[0]); err != nil {
		t.Fatal(err)
	}
	if err := e.LoadBlob(ctx, s, ref, io.Discard); !errors.Is(err, storage.ErrNotFound) {
		t.Fatal(err)
	}
}
