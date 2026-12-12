package oci

import (
	"errors"
	"testing"

	"github.com/enbu-net/enbu/pkg/storage"
)

func TestGraphDeletesOnlyTaggedRoots(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	rev := storage.Sum([]byte("retired"))
	name, err := storage.Name(storage.ArtifactCommit, rev)
	if err != nil {
		t.Fatal(err)
	}
	api := &fakeAPI{owner: "acme", ownerTyp: "Organization", versions: []fakeVersion{{1, nil}, {2, []string{name}}}}
	graph := (ociStore{packages: newGHCR(t, api)}).graph()
	store := storage.Operation(storage.MapErrors(graph, func(err error) error { return err }))
	if !storage.ArtifactGraph(store) {
		t.Fatal("lost graph identity")
	}
	for _, kind := range []storage.Kind{storage.ArtifactChunk, storage.ArtifactManifest, storage.ArtifactChanges} {
		if err := store.Delete(ctx, kind, rev); !errors.Is(err, storage.ErrUnsupported) {
			t.Fatal(kind, err)
		}
	}
	if err := store.Delete(ctx, storage.ArtifactCommit, rev); err != nil {
		t.Fatal(err)
	}
	if len(api.deleted) != 1 || api.deleted[0] != 2 {
		t.Fatal(api.deleted)
	}
}
