package wsp

import (
	"context"
	"errors"
	"io"
	"reflect"
	"slices"
	"sync/atomic"
	"testing"

	"github.com/enbu-net/enbu/pkg/storage"
	"github.com/enbu-net/enbu/pkg/storage/storagetest"
	"github.com/opencontainers/go-digest"
)

func TestSerialHeadReadsPreserveOrderAndMissingSemantics(t *testing.T) {
	t.Parallel()
	memory := storagetest.NewMemory()
	scope := storage.StateScope("ws", "resource")
	var revs []digest.Digest
	for _, name := range []string{"third", "first", "second"} {
		o := storagetest.Object(storage.KindState, scope, name, "ciphertext")
		if err := memory.Publish(context.Background(), o); err != nil {
			t.Fatal(err)
		}
		revs = append(revs, o.Rev)
	}
	revs = append(revs, digest.SHA384.FromString("absent"))
	var observed []digest.Digest
	store := storagetest.Wrap(memory, storagetest.Hooks{FetchHead: func(ctx context.Context, next storage.Store, k storage.Kind, s string, r digest.Digest) ([]byte, error) {
		observed = append(observed, r)
		return next.FetchHead(ctx, k, s, r)
	}})
	result, err := prefetchHeads(WithSerialHeadReads(context.Background()), store, scope, revs)
	if err != nil {
		t.Fatal(err)
	}
	// The missing head is asked for once more.
	if want := append(slices.Clone(revs), revs[3]); !reflect.DeepEqual(observed, want) {
		t.Fatalf("external read order changed: %v", observed)
	}
	for i, rev := range revs {
		if i == 3 {
			if !errors.Is(result[rev].err, storage.ErrNotFound) {
				t.Fatal("missing head not retained")
			}
		} else if result[rev].err != nil || digest.SHA384.FromBytes(result[rev].head) != rev {
			t.Fatalf("bad head: %+v", result[rev])
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := prefetchHeads(WithSerialHeadReads(ctx), store, scope, revs); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancellation: %v", err)
	}
}

func TestHeadReadTerminalFailureAbortsInBothModes(t *testing.T) {
	t.Parallel()
	for _, serial := range []bool{false, true} {
		t.Run(map[bool]string{false: "parallel", true: "serial"}[serial], func(t *testing.T) {
			t.Parallel()

			var calls atomic.Int32
			sentinel := io.ErrClosedPipe
			store := storagetest.Wrap(storagetest.NewMemory(), storagetest.Hooks{FetchHead: func(context.Context, storage.Store, storage.Kind, string, digest.Digest) ([]byte, error) {
				calls.Add(1)
				return nil, sentinel
			}})
			ctx := context.Background()
			if serial {
				ctx = WithSerialHeadReads(ctx)
			}
			got, err := prefetchHeads(ctx, store, storage.StateScope("ws", "resource"), []digest.Digest{digest.SHA384.FromString("a"), digest.SHA384.FromString("b")})
			if got != nil || !errors.Is(err, sentinel) {
				t.Fatalf("terminal failure was masked: %v %v", got, err)
			}
			if serial && calls.Load() != 1 {
				t.Fatal("serial fetch continued after terminal error")
			}
		})
	}
}
func TestCorruptHeadIsRetainedInBothModes(t *testing.T) {
	t.Parallel()
	for _, serial := range []bool{false, true} {
		store := storagetest.Wrap(storagetest.NewMemory(), storagetest.Hooks{FetchHead: func(context.Context, storage.Store, storage.Kind, string, digest.Digest) ([]byte, error) {
			return nil, storage.ErrCorrupt
		}})
		ctx := context.Background()
		if serial {
			ctx = WithSerialHeadReads(ctx)
		}
		rev := digest.SHA384.FromString("corrupt")
		got, err := prefetchHeads(ctx, store, storage.StateScope("ws", "resource"), []digest.Digest{rev})
		if err != nil || !errors.Is(got[rev].err, storage.ErrCorrupt) {
			t.Fatalf("corruption became terminal: %v %v", got, err)
		}
	}
}

func TestHeadOrderPicksTheSerialFetchOrderAndTheFirstFailure(t *testing.T) {
	t.Parallel()
	memory := storagetest.NewMemory()
	scope := storage.StateScope("ws", "resource")
	var revs []digest.Digest
	for _, name := range []string{"a", "b", "c"} {
		o := storagetest.Object(storage.KindState, scope, name, "ciphertext")
		if err := memory.Publish(context.Background(), o); err != nil {
			t.Fatal(err)
		}
		revs = append(revs, o.Rev)
	}
	reversed := func(n int) []int {
		out := make([]int, n)
		for i := range out {
			out[i] = n - 1 - i
		}
		return out
	}
	var observed []digest.Digest
	store := storagetest.Wrap(memory, storagetest.Hooks{FetchHead: func(ctx context.Context, next storage.Store, k storage.Kind, s string, r digest.Digest) ([]byte, error) {
		observed = append(observed, r)
		return next.FetchHead(ctx, k, s, r)
	}})
	got, err := prefetchHeads(WithHeadOrder(context.Background(), reversed), store, scope, revs)
	if err != nil || len(got) != len(revs) {
		t.Fatalf("fetch: %v %v", got, err)
	}
	if want := []digest.Digest{revs[2], revs[1], revs[0]}; !reflect.DeepEqual(observed, want) {
		t.Fatalf("order not followed: %v", observed)
	}

	// Whichever terminal failure the order reaches first is the one returned.
	first, second := io.ErrClosedPipe, io.ErrUnexpectedEOF
	failing := storagetest.Wrap(memory, storagetest.Hooks{FetchHead: func(_ context.Context, _ storage.Store, _ storage.Kind, _ string, r digest.Digest) ([]byte, error) {
		if r == revs[0] {
			return nil, first
		}
		return nil, second
	}})
	if _, err := prefetchHeads(WithHeadOrder(context.Background(), reversed), failing, scope, revs); !errors.Is(err, second) {
		t.Fatalf("reversed order returned %v", err)
	}
	if _, err := prefetchHeads(WithSerialHeadReads(context.Background()), failing, scope, revs); !errors.Is(err, first) {
		t.Fatalf("listed order returned %v", err)
	}
}
