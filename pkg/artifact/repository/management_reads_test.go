package repository

import (
	"bytes"
	"context"
	"crypto/sha512"
	"errors"
	"sync/atomic"
	"testing"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/storage"
	"github.com/enbu-net/enbu/pkg/storage/storagetest"
	"github.com/opencontainers/go-digest"
)

func TestManagementReadsCheckRootsAndOwnTheirBytes(t *testing.T) {
	t.Parallel()
	ctx := WithManagementReads(t.Context())
	var roots, pages atomic.Int64
	store := storagetest.Wrap(storagetest.NewMemory(), storagetest.Hooks{
		FetchHead: func(ctx context.Context, next storage.Store, kind storage.Kind, rev digest.Digest) ([]byte, error) {
			if kind == storage.ArtifactPage {
				pages.Add(1)
			} else {
				roots.Add(1)
			}
			return next.FetchHead(ctx, kind, rev)
		},
	})
	frame := bytes.Repeat([]byte{1}, artifact.MaxFrameBytes+7)
	id := sha512.Sum384(statementRoot(frame))
	for _, kind := range []storage.Kind{storage.ArtifactControl, storage.ArtifactKeys} {
		if err := publishManagement(ctx, store, kind, id, frame); err != nil {
			t.Fatal(err)
		}
		for range 3 {
			got, err := fetchManagement(ctx, store, kind, id)
			if err != nil || !bytes.Equal(frame, got) {
				t.Fatal("unexpected management bytes", err)
			}
			clear(got)
		}
	}
	if roots.Load() != 6 || pages.Load() != 4 {
		t.Fatalf("got %d roots and %d pages; want 6 fresh roots and two pages per namespace", roots.Load(), pages.Load())
	}
	if err := store.Delete(ctx, storage.ArtifactControl, address(id)); err != nil {
		t.Fatal(err)
	}
	if _, err := fetchManagement(ctx, store, storage.ArtifactControl, id); !errors.Is(err, storage.ErrNotFound) {
		t.Fatal("reused a missing root", err)
	}
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := fetchManagement(canceled, store, storage.ArtifactKeys, id); !errors.Is(err, context.Canceled) {
		t.Fatal("ignored cancellation", err)
	}
}

func TestManagementReadsRetryAndOperationBoundary(t *testing.T) {
	t.Parallel()
	ctx := WithManagementReads(t.Context())
	store := storagetest.NewMemory()
	frame := bytes.Repeat([]byte{3}, artifact.MaxFrameBytes+1)
	id := sha512.Sum384(statementRoot(frame))
	const kind = storage.ArtifactControl
	if err := publishManagement(ctx, store, kind, id, frame); err != nil {
		t.Fatal(err)
	}
	last := frame[artifact.MaxFrameBytes:]
	page := storage.Object{Kind: storage.ArtifactPage, Rev: storage.Sum(last), Head: last}
	if err := store.Delete(ctx, page.Kind, page.Rev); err != nil {
		t.Fatal(err)
	}
	if _, err := fetchManagement(ctx, store, kind, id); !errors.Is(err, storage.ErrNotFound) {
		t.Fatal("accepted a partial frame", err)
	}
	if err := store.Publish(ctx, page); err != nil {
		t.Fatal(err)
	}
	for _, c := range []context.Context{ctx, t.Context()} {
		got, err := fetchManagement(c, store, kind, id)
		if err != nil || !bytes.Equal(frame, got) {
			t.Fatal("cold and cached reads differ", err)
		}
	}
	if err := store.Delete(ctx, page.Kind, page.Rev); err != nil {
		t.Fatal(err)
	}
	for _, c := range []context.Context{WithManagementReads(ctx), t.Context()} {
		if _, err := fetchManagement(c, store, kind, id); !errors.Is(err, storage.ErrNotFound) {
			t.Fatal("carried a page into another operation", err)
		}
	}
}

func TestManagementReadBudget(t *testing.T) {
	t.Parallel()
	reads := &managementReads{}
	frame := make([]byte, 2*artifact.MaxFrameBytes)
	for i := range managementReadBudget/len(frame) + 1 {
		key := managementRef{id: artifact.Digest{byte(i)}, kind: storage.ArtifactKeys}
		reads.remember(key, frame)
		reads.remember(key, frame)
		if reads.used > managementReadBudget || reads.used != min((i+1)*len(frame), managementReadBudget) {
			t.Fatal("incorrect byte accounting", reads.used)
		}
	}
}
