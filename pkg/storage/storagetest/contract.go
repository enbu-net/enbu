package storagetest

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"slices"
	"sync"
	"testing"

	"github.com/enbu-net/enbu/pkg/storage"
	"github.com/opencontainers/go-digest"
)

func Object(kind storage.Kind, head string) storage.Object {
	return storage.Object{Kind: kind, Rev: storage.SumString(head), Head: []byte(head)}
}

// Contract exercises the publication order shared by flat stores and registry graphs.
func Contract(t *testing.T, s storage.Store) {
	t.Helper()
	ctx := t.Context()
	root := Object(storage.ArtifactCommit, "signed commit")
	control := Object(storage.ArtifactControl, "signed control")
	layer := Object(storage.ArtifactChunk, string(bytes.Repeat([]byte{7}, 2<<20)))
	for range 2 {
		for _, o := range []storage.Object{control, layer, root} {
			if err := s.Publish(ctx, o); err != nil {
				t.Fatal(o.Kind, err)
			}
		}
	}
	cold := storage.Operation(s)
	for _, o := range []storage.Object{control, root, layer} {
		got, err := cold.FetchHead(ctx, o.Kind, o.Rev)
		if err != nil || !bytes.Equal(got, o.Head) {
			t.Fatal("incorrect object", o.Kind, err)
		}
		refs, err := cold.Discover(ctx, o.Kind)
		want := []digest.Digest{o.Rev}
		if storage.ArtifactGraph(cold) && !o.Kind.ArtifactRoot() {
			want = nil
		}
		if err != nil || !slices.Equal(refs, want) {
			t.Fatal("discovery", o.Kind, refs, err)
		}
	}
	checkInvalid(t, s, root)
	checkConcurrent(t, s)
	err := s.Delete(ctx, root.Kind, root.Rev)
	switch {
	case errors.Is(err, storage.ErrUnsupported):
		if _, err := s.FetchHead(ctx, root.Kind, root.Rev); err != nil {
			t.Fatal(err)
		}
	case err != nil:
		t.Fatal(err)
	default:
		if _, err := s.FetchHead(ctx, root.Kind, root.Rev); !errors.Is(err, storage.ErrNotFound) {
			t.Fatal("fetch after delete", err)
		}
	}
}

func checkInvalid(t *testing.T, s storage.Store, o storage.Object) {
	t.Helper()
	ctx := t.Context()
	if _, err := s.FetchHead(ctx, "../escape", o.Rev); err == nil {
		t.Fatal("invalid kind")
	}
	if _, err := s.FetchHead(ctx, o.Kind, "sha256:xyz"); err == nil {
		t.Fatal("invalid digest")
	}
	o.Rev = storage.SumString("missing")
	if _, err := s.FetchHead(ctx, o.Kind, o.Rev); !errors.Is(err, storage.ErrNotFound) {
		t.Fatal("missing object", err)
	}
	if err := s.Publish(ctx, o); err == nil {
		t.Fatal("digest mismatch")
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := s.Discover(cancelled, o.Kind); err == nil {
		t.Fatal("ignored cancellation")
	}
}

func checkConcurrent(t *testing.T, s storage.Store) {
	t.Helper()
	ctx := t.Context()
	var wg sync.WaitGroup
	objects := make([]storage.Object, 8)
	errs := make([]error, len(objects))
	for i := range objects {
		objects[i] = Object(storage.ArtifactCommit, fmt.Sprintf("concurrent-%d", i))
		wg.Go(func() { errs[i] = storage.Operation(s).Publish(ctx, objects[i]) })
	}
	wg.Wait()
	refs, err := storage.Operation(s).Discover(ctx, storage.ArtifactCommit)
	if err != nil {
		t.Fatal(err)
	}
	for i, o := range objects {
		if errs[i] != nil || !slices.Contains(refs, o.Rev) {
			t.Fatalf("publication %d missing: %v", i, errs[i])
		}
	}
}
