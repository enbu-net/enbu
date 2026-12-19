package repository

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"testing"

	"github.com/enbu-net/enbu/pkg/age"
	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/signing"
	"github.com/enbu-net/enbu/pkg/storage"
	"github.com/enbu-net/enbu/pkg/storage/storagetest"
	"github.com/opencontainers/go-digest"
)

// Persist signed, authorized label changes. A new reader must load their
// actual ancestry, not take a shortcut through an in-memory Controls index.
func controlHistory(tb testing.TB, changes int) (*Repository, artifact.Digest) {
	tb.Helper()
	ctx := tb.Context()
	store := storagetest.NewMemory()
	founder, err := age.GenerateKeyPair()
	if err != nil {
		tb.Fatal(err)
	}
	signer, err := signing.NewSoftwareSigner(make([]byte, signing.SoftwareSeedSize))
	if err != nil {
		tb.Fatal(err)
	}
	defer signer.Close()
	repo, err := Initialize(ctx, store, artifact.ID{1}, artifact.ID{2}, signer, founder.PublicKey)
	if err != nil {
		tb.Fatal(err)
	}
	controls, err := repo.OpenControls(ctx, artifact.Digest{})
	if err != nil {
		tb.Fatal(err)
	}
	body := controls.Head.control
	parent := repo.Genesis
	for i := range changes {
		body.Parents = []artifact.Digest{parent}
		body.Spaces = slices.Clone(body.Spaces) // never edit a verified record
		body.Spaces[0].Labels = map[string]string{"revision": strconv.Itoa(i)}
		wire, id, err := body.Sign(signer)
		if err != nil {
			tb.Fatal(err)
		}
		if err := publishManagement(ctx, store, storage.ArtifactControl, id, wire); err != nil {
			tb.Fatal(err)
		}
		parent = id
	}
	return repo, parent
}

func pinnedHistory(tb testing.TB, changes int) func() int {
	tb.Helper()
	repo, tip := controlHistory(tb, changes)
	reads := 0
	repo.Store = storagetest.Wrap(repo.Store, storagetest.Hooks{
		FetchHead: func(ctx context.Context, next storage.Store, kind storage.Kind, id digest.Digest) ([]byte, error) {
			reads++
			return next.FetchHead(ctx, kind, id)
		},
		// The pin supplies the latest record despite a stale listing.
		Discover: func(context.Context, storage.Store, storage.Kind) ([]digest.Digest, error) {
			return []digest.Digest{address(repo.Genesis)}, nil
		},
	})
	return func() int {
		reads = 0
		repo.verified = nil // a cold open, as in a new operation
		controls, err := repo.OpenControls(tb.Context(), tip)
		if err != nil {
			tb.Fatal(err)
		}
		if controls.Head.ID() != tip || len(controls.records) != changes+1 || reads > 2*(changes+1) {
			tb.Fatalf("tip=%x, controls=%d, reads=%d", controls.Head.ID(), len(controls.records), reads)
		}
		return reads
	}
}

func TestDeepPinnedControlHistory(t *testing.T) {
	t.Parallel()
	const changes = 1025
	if reads := pinnedHistory(t, changes)(); reads != changes+1 {
		t.Fatalf("fetched %d records, want one read per Control", reads)
	}
}

func BenchmarkColdControlHistory(b *testing.B) {
	open := pinnedHistory(b, 20_001)
	var reads int
	for b.Loop() {
		reads = open()
	}
	b.ReportMetric(float64(reads), "reads/op")
}

func TestControlHistoryBudgets(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	repo, tip := controlHistory(t, 2)
	repo.verified = nil
	loader := newControlLoader(repo, newControls())
	loader.readsLeft = 2
	if err := loader.load(ctx, tip); !errors.Is(err, storage.ErrDiscoveryLimit) {
		t.Fatalf("record budget: %v", err)
	}
	// Without kept drafts or links, each resumed step rereads its link
	// by address and each record again to verify it, and those reads
	// count: three records, two links, three verifications.
	for reads, want := range map[int]error{7: storage.ErrDiscoveryLimit, 8: nil} {
		repo.verified = nil
		loader = newControlLoader(repo, newControls())
		loader.readsLeft, loader.edgeBudget, loader.draftBudget = reads, 0, 0
		if err := loader.load(ctx, tip); !errors.Is(err, want) || err == nil && len(loader.controls.records) != 3 {
			t.Fatalf("re-reading links with %d reads: %v", reads, err)
		}
	}
	for reads, want := range map[int]error{5: storage.ErrDiscoveryLimit, 6: nil} {
		repo.verified = nil
		loader = newControlLoader(repo, newControls())
		loader.readsLeft, loader.draftBudget = reads, 0
		if err := loader.load(ctx, tip); !errors.Is(err, want) || err == nil && len(loader.controls.records) != 3 {
			t.Fatalf("re-reading drafts with %d reads: %v", reads, err)
		}
	}
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	if err := loader.load(canceled, tip); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled load: %v", err)
	}
}

func TestControlDiscoveryKeepsPinAndGlobalErrorsStrict(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	repo, tip := controlHistory(t, 1)
	backend := repo.Store
	unavailable := errors.New("storage unavailable")
	for _, problem := range []error{storage.ErrTooLarge, storage.ErrCorrupt, storage.ErrDiscoveryLimit, unavailable} {
		repo.Store = storagetest.Wrap(backend, storagetest.Hooks{
			FetchHead: func(ctx context.Context, next storage.Store, kind storage.Kind, id digest.Digest) ([]byte, error) {
				if id == address(tip) {
					return nil, problem
				}
				return next.FetchHead(ctx, kind, id)
			},
		})
		if controls, err := repo.OpenControls(ctx, tip); !errors.Is(err, problem) || controls != nil {
			t.Fatalf("lost pinned error %v: %v", problem, err)
		}
		controls, err := repo.OpenControls(ctx, artifact.Digest{})
		if !errors.Is(err, problem) || controls != nil {
			t.Fatalf("lost operation error %v: %v", problem, err)
		}
	}
}

func TestControlOpenRetriesMissingParentOnNextOperation(t *testing.T) {
	t.Parallel()
	repo, tip := controlHistory(t, 3)
	ctx := t.Context()
	initial, err := repo.OpenControls(ctx, tip)
	if err != nil {
		t.Fatal(err)
	}
	parent := initial.Head.control.Parents[0]
	repo.verified = nil // the next operation opens a new Repository
	reads := map[digest.Digest]int{}
	unavailable := true
	repo.Store = storagetest.Wrap(repo.Store, storagetest.Hooks{
		FetchHead: func(ctx context.Context, next storage.Store, kind storage.Kind, id digest.Digest) ([]byte, error) {
			reads[id]++
			if id == address(parent) && unavailable {
				return nil, storage.ErrNotFound
			}
			return next.FetchHead(ctx, kind, id)
		},
	})
	controls, err := repo.OpenControls(ctx, artifact.Digest{})
	if err != nil || len(controls.records) != 2 {
		t.Fatalf("expected readable prefix while parent was unavailable: %v", err)
	}
	for id, n := range reads {
		if n != 1 {
			t.Fatalf("open retried %s %d times", id, n)
		}
	}
	unavailable = false
	controls, err = repo.OpenControls(ctx, controls.Head.ID())
	if err != nil || controls.Head.ID() != tip || len(controls.records) != 4 {
		t.Fatalf("next open did not recover exact Control lineage: %v", err)
	}
}
