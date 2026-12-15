package repository

import (
	"context"
	"errors"
	"strconv"
	"testing"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/storage"
	"github.com/enbu-net/enbu/pkg/storage/storagetest"
	"github.com/opencontainers/go-digest"
)

// Persist signed, authorized label changes. A new reader must load their
// actual ancestry, not take a shortcut through an in-memory Controls index.
func controlHistory(t *testing.T, changes int) (*Repository, artifact.Digest) {
	t.Helper()
	ctx := t.Context()
	store := storagetest.NewMemory()
	founder, _, signer := cutDevice(t, 3)
	repo, err := Initialize(ctx, store, artifact.ID{1}, artifact.ID{2}, signer, founder.Recipient)
	if err != nil {
		t.Fatal(err)
	}
	controls, err := repo.OpenControls(ctx, artifact.Digest{})
	if err != nil {
		t.Fatal(err)
	}
	body := controls.Head.control
	parent := repo.Genesis
	for i := range changes {
		body.Parents = []artifact.Digest{parent}
		body.Spaces[0].Labels = map[string]string{"revision": strconv.Itoa(i)}
		wire, id, err := body.Sign(signer)
		if err != nil {
			t.Fatal(err)
		}
		if err := publishManagement(ctx, store, storage.ArtifactControl, id, wire); err != nil {
			t.Fatal(err)
		}
		parent = id
	}
	return repo, parent
}

func TestDeepPinnedControlHistory(t *testing.T) {
	t.Parallel()
	const changes = 1025
	repo, tip := controlHistory(t, changes)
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
	controls, err := repo.OpenControls(t.Context(), tip)
	if err != nil {
		t.Fatal(err)
	}
	if controls.Head.ID() != tip || len(controls.records) != changes+1 || reads != changes+1 {
		t.Fatalf("tip=%x, controls=%d, reads=%d", controls.Head.ID(), len(controls.records), reads)
	}
}

func TestControlHistoryBudgets(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	repo, tip := controlHistory(t, 2)
	loader := newControlLoader(repo, newControls())
	loader.readsLeft = 2
	if err := loader.load(ctx, tip); !errors.Is(err, storage.ErrDiscoveryLimit) {
		t.Fatalf("record budget: %v", err)
	}
	loader = newControlLoader(repo, newControls())
	loader.edgesLeft = 1
	if err := loader.load(ctx, tip); !errors.Is(err, storage.ErrDiscoveryLimit) {
		t.Fatalf("edge budget: %v", err)
	}
	loader = newControlLoader(repo, newControls())
	loader.draftBudget = 0
	if err := loader.load(ctx, tip); err != nil || len(loader.controls.records) != 3 {
		t.Fatalf("re-reading drafts: %d records, %v", len(loader.controls.records), err)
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
		if errors.Is(problem, storage.ErrDiscoveryLimit) || errors.Is(problem, unavailable) {
			if !errors.Is(err, problem) || controls != nil {
				t.Fatalf("lost operation error %v: %v", problem, err)
			}
			continue
		}
		if err != nil || controls.Head.ID() != repo.Genesis {
			t.Fatalf("unreadable candidate %v hid verified genesis: %v", problem, err)
		}
	}
}
