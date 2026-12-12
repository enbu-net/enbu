package storage_test

import (
	"bytes"
	"errors"
	"fmt"
	"testing"

	"github.com/enbu-net/enbu/pkg/storage"
	"github.com/opencontainers/go-digest"
)

func graphObject(kind storage.Kind, n int) storage.Object {
	data := fmt.Appendf(nil, "object %s %d", kind, n)
	return storage.Object{Kind: kind, Head: data, Rev: storage.Sum(data)}
}

func TestArtifactOCIRecordAnchorsAllLayers(t *testing.T) {
	t.Parallel()
	for _, size := range []int{1, 127, 128, 257} {
		t.Run(fmt.Sprint(size), func(t *testing.T) {
			t.Parallel()
			checkRecordGraph(t, size)
		})
	}
}

func checkRecordGraph(t *testing.T, n int) {
	t.Helper()
	ctx := t.Context()
	_, backend := newFakeRegistry(t)
	record := graphObject(storage.ArtifactCommit, 0)
	for pass := range 2 {
		store := storage.ArtifactRepository(storage.Operation(backend))
		for i := range n {
			if err := store.Publish(ctx, graphObject(storage.ArtifactChunk, i)); err != nil {
				t.Fatal(err)
			}
		}
		ids, err := store.Discover(ctx, record.Kind, "")
		if err != nil || len(ids) != pass {
			t.Fatalf("premature discovery: %d %v", len(ids), err)
		}
		if err := store.Publish(ctx, record); err != nil {
			t.Fatal(err)
		}
	}
	store := storage.ArtifactRepository(storage.Operation(backend))
	ids, err := store.Discover(ctx, storage.ArtifactChunk, "")
	if err != nil || len(ids) != 0 {
		t.Fatal("chunk tags", len(ids), err)
	}
	ids, err = store.Discover(ctx, record.Kind, "")
	if err != nil || len(ids) != 1 || ids[0] != record.Rev {
		t.Fatal(ids, err)
	}
	for _, obj := range []storage.Object{record, graphObject(storage.ArtifactChunk, n-1), graphObject(storage.ArtifactChunk, 0)} {
		got, err := store.FetchHead(ctx, obj.Kind, "", obj.Rev)
		if err != nil || !bytes.Equal(got, obj.Head) {
			t.Fatal(obj.Kind, err)
		}
	}
}

func TestArtifactOCIRetryAfterLayerLoss(t *testing.T) {
	t.Parallel()
	registry, backend := newFakeRegistry(t)
	ctx := t.Context()
	chunk := graphObject(storage.ArtifactChunk, 1)
	record := graphObject(storage.ArtifactControl, 0)
	registry.loseBeforeManifest = map[string]int{digest.FromBytes(chunk.Head).String(): 1}
	for attempt := range 2 {
		store := storage.ArtifactRepository(storage.Operation(backend))
		if err := store.Publish(ctx, chunk); err != nil {
			t.Fatal(err)
		}
		err := store.Publish(ctx, record)
		if (err == nil) != (attempt == 1) {
			t.Fatal("unexpected publication", attempt, err)
		}
	}
	cold := storage.ArtifactRepository(storage.Operation(backend))
	if _, err := cold.FetchHead(ctx, record.Kind, "", record.Rev); err != nil {
		t.Fatal(err)
	}
	registry.mu.Lock()
	delete(registry.blobs, digest.FromBytes(chunk.Head).String())
	registry.mu.Unlock()
	if _, err := cold.FetchHead(ctx, chunk.Kind, "", chunk.Rev); !errors.Is(err, storage.ErrNotFound) {
		t.Fatal("missing layer", err)
	}
}

func TestArtifactOCIRetainedRecordKeepsSharedLayer(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	registry, backend := newFakeRegistry(t)
	shared := graphObject(storage.ArtifactChunk, 1)
	old, kept := graphObject(storage.ArtifactCommit, 1), graphObject(storage.ArtifactCommit, 2)
	for _, record := range []storage.Object{old, kept} {
		graph := storage.ArtifactRepository(storage.Operation(backend))
		if err := graph.Publish(ctx, shared); err != nil {
			t.Fatal(err)
		}
		if err := graph.Publish(ctx, record); err != nil {
			t.Fatal(err)
		}
	}
	// Plain OCI has no portable delete operation. Simulate the provider
	// retiring one record and collecting its private layer at the registry.
	name, err := storage.Name(old.Kind, "", old.Rev)
	if err != nil {
		t.Fatal(err)
	}
	registry.mu.Lock()
	delete(registry.manifests, digest.FromBytes(registry.manifests[name]).String())
	delete(registry.manifests, name)
	delete(registry.blobs, digest.FromBytes(old.Head).String())
	registry.mu.Unlock()
	cold := storage.ArtifactRepository(storage.Operation(backend))
	ids, err := cold.Discover(ctx, kept.Kind, "")
	if err != nil || len(ids) != 1 || ids[0] != kept.Rev {
		t.Fatal(err, ids)
	}
	if _, err := cold.FetchHead(ctx, old.Kind, "", old.Rev); !errors.Is(err, storage.ErrNotFound) {
		t.Fatal(err)
	}
	for _, o := range []storage.Object{kept, shared} {
		data, err := cold.FetchHead(ctx, o.Kind, "", o.Rev)
		if err != nil || !bytes.Equal(o.Head, data) {
			t.Fatal(err)
		}
	}
}
