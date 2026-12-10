package storage_test

import (
	"bytes"
	"errors"
	"testing"

	"github.com/enbu-net/enbu/pkg/storage"
	"github.com/enbu-net/enbu/pkg/storage/local"
	"github.com/enbu-net/enbu/pkg/storage/s3"
)

func TestArtifactNamespace(t *testing.T) {
	t.Parallel()
	artifactNamespace(t, local.New(t.TempDir()))
}
func TestOCIArtifactNamespace(t *testing.T) {
	t.Parallel()
	_, backend := newFakeRegistry(t)
	artifactNamespace(t, backend)
}
func TestS3ArtifactNamespace(t *testing.T) {
	t.Parallel()
	client, bucket := minis3Client(t)
	artifactNamespace(t, s3.New(client, bucket, "workspace"))
}
func artifactNamespace(t *testing.T, backend storage.Store) {
	t.Helper()
	ctx := t.Context()
	data := bytes.Repeat([]byte{7}, 2<<20)
	o := storage.Object{Kind: storage.ArtifactChunk, Head: data, Rev: storage.Sum(data)}
	if err := backend.Publish(ctx, o); err != nil {
		t.Fatal(err)
	}
	if err := backend.Publish(ctx, o); err != nil {
		t.Fatal(err)
	}
	name, err := storage.Name(o.Kind, "", o.Rev)
	if err != nil || name != "a2-chunk-"+o.Rev.Encoded() {
		t.Fatal(name, err)
	}
	if !bytes.Equal(storage.Frame(o), data) {
		t.Fatal("unexpected chunk framing")
	}
	got, err := backend.FetchHead(ctx, o.Kind, "", o.Rev)
	if err != nil || !bytes.Equal(got, data) {
		t.Fatal("chunk round trip", err)
	}
	listed, err := backend.Discover(ctx, o.Kind, "")
	if err != nil || len(listed) != 1 || listed[0] != o.Rev {
		t.Fatal(listed, err)
	}
	other, err := backend.Discover(ctx, storage.ArtifactCommit, "")
	if err != nil || len(other) != 0 {
		t.Fatal(other, err)
	}
	if _, err := backend.OpenPayload(ctx, o.Kind, "", o.Rev); !errors.Is(err, storage.ErrNotFound) {
		t.Fatal(err)
	}
	if _, _, err := o.Kind.ReadHead(bytes.NewReader(data), int64(len(data)), storage.Sum(nil)); !errors.Is(err, storage.ErrCorrupt) {
		t.Fatal(err)
	}
	if _, _, err := o.Kind.ReadHead(bytes.NewReader(nil), o.Kind.HeadLimit()+1, o.Rev); !errors.Is(err, storage.ErrTooLarge) {
		t.Fatal(err)
	}
	o.Payload = []byte("extra layer")
	if err := storage.ValidateObject(o); !errors.Is(err, storage.ErrCorrupt) {
		t.Fatal(err)
	}
}
