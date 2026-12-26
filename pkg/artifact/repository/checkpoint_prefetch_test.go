package repository

import (
	"context"
	"errors"
	"slices"
	"testing"
	"testing/synctest"
	"time"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/storage"
	"github.com/enbu-net/enbu/pkg/storage/storagetest"
	"github.com/opencontainers/go-digest"
)

func TestCheckpointLeafPrefetchPreservesOrderAndBounds(t *testing.T) {
	t.Parallel()
	e := testEpoch(t)
	store := storagetest.NewMemory()
	want := make([]uint64, 5*pageWidth)
	for i := range want {
		want[i] = uint64(i)
	}
	const kind = storage.ArtifactInventory
	root, err := writePages(t.Context(), e, store, kind, want)
	if err != nil {
		t.Fatal(err)
	}
	var p page[uint64]
	if err := e.get(t.Context(), store, kind, root, &p); err != nil || len(p.Children) != 5 {
		t.Fatal(p, err)
	}
	probe := &historyProbeStore{Store: store, parallel: true, kind: kind, gate: make(chan struct{}), pair: [2]digest.Digest{address(p.Children[0]), address(p.Children[1])}}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	got, err := readPages[uint64](ctx, e, probe, kind, root)
	if err != nil || !slices.Equal(got, want) || probe.peak.Load() != 2 || probe.reads.Load() != 6 {
		t.Fatal(got, err, probe.peak.Load(), probe.reads.Load())
	}
	probe.missing = address(p.Children[1])
	if got, err := readPages[uint64](ctx, e, probe, kind, root); got != nil || !errors.Is(err, storage.ErrNotFound) {
		t.Fatal(got, err)
	}
	probe.missing = ""
	probe.fail = address(p.Children[0])
	if got, err := readPages[uint64](ctx, e, probe, kind, root); got != nil || !errors.Is(err, storage.ErrCorrupt) {
		t.Fatal(got, err)
	}
}

func TestCheckpointLeafPrefetchRejectsRepeatedAddressBeforeReadingIt(t *testing.T) {
	t.Parallel()
	e := testEpoch(t)
	store := storagetest.NewMemory()
	const kind = storage.ArtifactInventory
	leaf, err := writePages(t.Context(), e, store, kind, []uint64{1})
	if err != nil {
		t.Fatal(err)
	}
	root, err := e.put(t.Context(), store, kind, &page[uint64]{Kind: "inventory", Level: 1, Entries: []uint64{}, Children: []artifact.Digest{leaf, leaf}})
	if err != nil {
		t.Fatal(err)
	}
	probe := &historyProbeStore{Store: store, parallel: true, kind: kind}
	got, err := readPages[uint64](t.Context(), e, probe, kind, root)
	if got != nil || !errors.Is(err, artifact.ErrInvalid) || probe.reads.Load() != 2 || probe.peak.Load() != 1 {
		t.Fatal(got, err, probe.reads.Load(), probe.peak.Load())
	}
}

func TestCheckpointLeafPrefetchAcrossInteriorPages(t *testing.T) {
	t.Parallel()
	e := testEpoch(t)
	store := storagetest.NewMemory()
	want := make([]uint64, 4*pageWidth)
	for i := range want {
		want[i] = uint64(i)
	}
	// Only leaves cut short by their size fill a level-1 page before the
	// receipt limit, so build the tree of two such pages by hand.
	const kind = storage.ArtifactInventory
	branches := make([]artifact.Digest, 0, 2)
	for half := range slices.Chunk(want, 2*pageWidth) {
		id, err := writePages(t.Context(), e, store, kind, half)
		if err != nil {
			t.Fatal(err)
		}
		branches = append(branches, id)
	}
	root, err := e.put(t.Context(), store, kind, &page[uint64]{Kind: "inventory", Level: 2, Entries: []uint64{}, Children: branches})
	if err != nil {
		t.Fatal(err)
	}
	var top, branch page[uint64]
	if err := e.get(t.Context(), store, kind, root, &top); err != nil || len(top.Children) != 2 {
		t.Fatal(top, err)
	}
	if err := e.get(t.Context(), store, kind, top.Children[0], &branch); err != nil || len(branch.Children) != 2 {
		t.Fatal(branch, err)
	}
	probe := &historyProbeStore{Store: store, parallel: true, kind: kind, gate: make(chan struct{}), pair: [2]digest.Digest{address(branch.Children[0]), address(branch.Children[1])}}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	got, err := readPages[uint64](ctx, e, probe, kind, root)
	if err != nil || !slices.Equal(got, want) || probe.peak.Load() != 2 || probe.reads.Load() != 7 {
		t.Fatal(got, err, probe.peak.Load(), probe.reads.Load())
	}
}

// A failed first fetch can stop the sibling, but a failed second fetch must
// leave the first free to report its earlier error. Synchronize the readers
// without wall-clock timing.
func TestCheckpointLeafPrefetchFailureOrder(t *testing.T) {
	t.Parallel()
	e := testEpoch(t)
	store := storagetest.NewMemory()
	const kind = storage.ArtifactInventory
	want := make([]uint64, 2*pageWidth)
	for i := range want {
		want[i] = uint64(i)
	}
	root, err := writePages(t.Context(), e, store, kind, want)
	if err != nil {
		t.Fatal(err)
	}
	var p page[uint64]
	if err := e.get(t.Context(), store, kind, root, &p); err != nil || len(p.Children) != 2 {
		t.Fatal(p, err)
	}
	first, second := address(p.Children[0]), address(p.Children[1])
	t.Run("first fails", func(t *testing.T) {
		t.Parallel()
		synctest.Test(t, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			siblingStarted := make(chan struct{})
			siblingCancelled := make(chan error, 1)
			wrapped := storagetest.Wrap(store, storagetest.Hooks{
				FetchHead: func(ctx context.Context, next storage.Store, k storage.Kind, rev digest.Digest) ([]byte, error) {
					switch rev {
					case first:
						<-siblingStarted
						return nil, storage.ErrCorrupt
					case second:
						close(siblingStarted)
						<-ctx.Done()
						siblingCancelled <- ctx.Err()
						return nil, ctx.Err()
					default:
						return next.FetchHead(ctx, k, rev)
					}
				},
			})
			probe := &historyProbeStore{Store: wrapped, kind: kind, parallel: true}
			done := make(chan struct{})
			var got []uint64
			var err error
			go func() {
				got, err = readPages[uint64](ctx, e, probe, kind, root)
				close(done)
			}()
			synctest.Wait()
			select {
			case <-done:
				if got != nil || !errors.Is(err, storage.ErrCorrupt) || ctx.Err() != nil {
					t.Fatal(got, err, ctx.Err())
				}
				if err := <-siblingCancelled; !errors.Is(err, context.Canceled) {
					t.Fatal(err)
				}
			default:
				t.Fatal("the earlier failure did not cancel and join its sibling")
			}
		})
	})
	t.Run("second fails", func(t *testing.T) {
		t.Parallel()
		synctest.Test(t, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			releaseFirst := make(chan struct{})
			wrapped := storagetest.Wrap(store, storagetest.Hooks{
				FetchHead: func(ctx context.Context, next storage.Store, k storage.Kind, rev digest.Digest) ([]byte, error) {
					switch rev {
					case first:
						select {
						case <-releaseFirst:
							return nil, storage.ErrCorrupt
						case <-ctx.Done():
							return nil, ctx.Err()
						}
					case second:
						return nil, storage.ErrNotFound
					default:
						return next.FetchHead(ctx, k, rev)
					}
				},
			})
			probe := &historyProbeStore{Store: wrapped, kind: kind, parallel: true}
			done := make(chan struct{})
			var got []uint64
			var err error
			go func() {
				got, err = readPages[uint64](ctx, e, probe, kind, root)
				close(done)
			}()
			synctest.Wait()
			select {
			case <-done:
				t.Fatal("the later failure stopped the earlier fetch", got, err)
			default:
			}
			close(releaseFirst)
			<-done
			if got != nil || !errors.Is(err, storage.ErrCorrupt) || ctx.Err() != nil {
				t.Fatal(got, err, ctx.Err())
			}
		})
	})
}
