package wsp

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"reflect"
	"testing"

	"github.com/enbu-net/enbu/pkg/storage"
	"github.com/enbu-net/enbu/pkg/storage/storagetest"
	"github.com/opencontainers/go-digest"
)

func TestControlBudgetCountsMalformedAndMissingObjects(t *testing.T) {
	t.Parallel()
	for _, missing := range []bool{false, true} {
		t.Run(fmt.Sprintf("missing-%t", missing), func(t *testing.T) {
			t.Parallel()
			base, _, genesis := workspace(t)
			refs := []digest.Digest{digest.SHA384.FromString("bad-a"), digest.SHA384.FromString("bad-b")}
			// A missing or corrupt object is asked for once more, never
			// more: at most two requests per object within the budget.
			read := map[digest.Digest]bool{}
			reads := 0
			store := storagetest.Wrap(base, storagetest.Hooks{
				Discover: func(context.Context, storage.Store, storage.Kind, string) ([]digest.Digest, error) { return refs, nil },
				FetchHead: func(ctx context.Context, next storage.Store, kind storage.Kind, scope string, rev digest.Digest) ([]byte, error) {
					read[rev] = true
					reads++
					if rev == genesis {
						return next.FetchHead(ctx, kind, scope, rev)
					}
					if missing {
						return nil, storage.ErrNotFound
					}
					return []byte("invalid"), nil
				},
			})
			if _, err := (Limits{Controls: 2}).LoadControl(context.Background(), store, testWorkspace, genesis, nil); !errors.Is(err, ErrInvalid) {
				t.Fatalf("untrusted controls bypassed count budget: %v", err)
			}
			if len(read) > 2 || reads > 2*len(read) {
				t.Fatalf("fetched %d heads in %d requests beyond budget 2", len(read), reads)
			}
		})
	}
}

func TestControlReadsARejectedReferenceOnce(t *testing.T) {
	t.Parallel()
	base, _, genesis := workspace(t)
	bad := digest.SHA384.FromString("repeated invalid control")
	reads := 0
	store := storagetest.Wrap(base, storagetest.Hooks{
		Discover: func(context.Context, storage.Store, storage.Kind, string) ([]digest.Digest, error) {
			return []digest.Digest{bad, bad, bad}, nil
		},
		FetchHead: func(ctx context.Context, next storage.Store, kind storage.Kind, scope string, rev digest.Digest) ([]byte, error) {
			if rev == genesis {
				return next.FetchHead(ctx, kind, scope, rev)
			}
			reads++
			return []byte("invalid"), nil
		},
	})
	if _, err := LoadControl(context.Background(), store, testWorkspace, genesis, nil); err != nil {
		t.Fatal(err)
	}
	if reads != 1 {
		t.Fatalf("fetched repeated rejected reference %d times", reads)
	}
}

func TestControlChecksByteBudgetAfterTheLastHead(t *testing.T) {
	t.Parallel()
	for _, over := range []bool{false, true} {
		t.Run(fmt.Sprintf("over-%t", over), func(t *testing.T) {
			t.Parallel()
			base, _, genesis := workspace(t)
			root, err := base.FetchHead(context.Background(), storage.KindControl, "", genesis)
			if err != nil {
				t.Fatal(err)
			}
			junk := []byte("invalid control metadata")
			limits := Limits{ControlBytes: len(root) + len(junk)}
			if over {
				limits.ControlBytes--
			}
			bad := digest.SHA384.FromBytes(junk)
			store := storagetest.Wrap(base, storagetest.Hooks{
				Discover: func(context.Context, storage.Store, storage.Kind, string) ([]digest.Digest, error) {
					return []digest.Digest{bad}, nil
				},
				FetchHead: func(ctx context.Context, next storage.Store, kind storage.Kind, scope string, rev digest.Digest) ([]byte, error) {
					if rev == genesis {
						return next.FetchHead(ctx, kind, scope, rev)
					}
					return junk, nil
				},
			})
			_, err = limits.LoadControl(context.Background(), store, testWorkspace, genesis, nil)
			if over != errors.Is(err, ErrInvalid) {
				t.Fatalf("last-head byte budget over=%t: %v", over, err)
			}
		})
	}
}

func TestControlCountsGenesisAgainstItsByteBudget(t *testing.T) {
	t.Parallel()
	base, _, genesis := workspace(t)
	blob, err := base.FetchHead(context.Background(), storage.KindControl, "", genesis)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := (Limits{ControlBytes: len(blob) - 1}).LoadControl(context.Background(), base, testWorkspace, genesis, nil); !errors.Is(err, ErrInvalid) {
		t.Fatalf("genesis bypassed byte budget: %v", err)
	}
}

func TestStateLoadingBoundsAggregateInvalidHeadBytes(t *testing.T) {
	t.Parallel()
	f := newStateFixture(t)
	refs := make([]digest.Digest, 40)
	for i := range refs {
		refs[i] = digest.SHA384.FromString(fmt.Sprintf("oversized-state-%d", i))
	}
	blob := bytes.Repeat([]byte("!"), 1<<20)
	reads := 0
	store := storagetest.Wrap(f.store, storagetest.Hooks{
		Discover: func(context.Context, storage.Store, storage.Kind, string) ([]digest.Digest, error) { return refs, nil },
		FetchHead: func(context.Context, storage.Store, storage.Kind, string, digest.Digest) ([]byte, error) {
			reads++
			return blob, nil
		},
	})
	ctx := WithSerialHeadReads(context.Background())
	if _, err := LoadStates(ctx, store, f.view, testWorkspace, testResource); !errors.Is(err, ErrInvalid) {
		t.Fatalf("state metadata bypassed aggregate read budget: %v", err)
	}
	if reads > 32+headFetches {
		t.Fatalf("state loader read %d MiB after crossing budget", reads)
	}
}

func TestControlDiscoveryOrderDoesNotChangeAncestorReads(t *testing.T) {
	t.Parallel()
	// Serial reads, as the simulation makes them: parallel batches fetch in any order.
	ctx := WithSerialHeadReads(context.Background())
	base, alice, genesis := workspace(t)
	g := load(t, base, genesis).Heads[0]
	var leaves []digest.Digest
	for range 4 {
		bob := newActor(t, false)
		parentControl := withPeople(Control{Workspace: testWorkspace, Parents: []digest.Digest{genesis}, Height: 1, Author: alice.p.ID}, alice.p, bob.p)
		parent, err := SignControl(&g.Control, parentControl, alice.signer)
		if err != nil {
			t.Fatal(err)
		}
		publishRaw(t, base, parent)
		childControl := withPeople(Control{Workspace: testWorkspace, Parents: []digest.Digest{digest.SHA384.FromBytes(parent)}, Height: 2, Author: alice.p.ID}, alice.p, bob.p)
		child, err := SignControl(&parentControl, childControl, alice.signer)
		if err != nil {
			t.Fatal(err)
		}
		publishRaw(t, base, child)
		leaves = append(leaves, digest.SHA384.FromBytes(child))
	}
	var expected []digest.Digest
	for _, reverse := range []bool{false, true} {
		refs := append([]digest.Digest(nil), leaves...)
		if reverse {
			for i, j := 0, len(refs)-1; i < j; i, j = i+1, j-1 {
				refs[i], refs[j] = refs[j], refs[i]
			}
		}
		var reads []digest.Digest
		store := storagetest.Wrap(base, storagetest.Hooks{
			Discover: func(context.Context, storage.Store, storage.Kind, string) ([]digest.Digest, error) { return refs, nil },
			FetchHead: func(ctx context.Context, next storage.Store, kind storage.Kind, scope string, rev digest.Digest) ([]byte, error) {
				reads = append(reads, rev)
				return next.FetchHead(ctx, kind, scope, rev)
			},
		})
		view, err := LoadControl(ctx, store, testWorkspace, genesis, nil)
		if err != nil || len(view.Heads) != 4 {
			t.Fatalf("hidden parents = %v, %v", view, err)
		}
		if len(reads) != 9 {
			t.Fatalf("ancestor traversal fetched %d heads, want nine unique heads", len(reads))
		}
		if !reverse {
			expected = reads
		} else if !reflect.DeepEqual(expected, reads) {
			t.Fatal("storage listing order changed ancestor fetch order")
		}
	}
}

func TestStateReadBudgetPermitsExactTotal(t *testing.T) {
	t.Parallel()
	f := newStateFixture(t)
	rev := f.publish(t, f.state(f.alice), f.alice, "one legitimate state")
	head, err := f.store.FetchHead(context.Background(), storage.KindState, storage.StateScope(testWorkspace, testResource), rev)
	if err != nil {
		t.Fatal(err)
	}
	f.view.limits = Limits{StateBytes: len(head)}
	if view, err := LoadStates(context.Background(), f.store, f.view, testWorkspace, testResource); err != nil || view.Graph.Len() != 1 {
		t.Fatalf("exact state byte budget = %v, %v", view, err)
	}
	f.view.limits.StateBytes--
	if _, err := LoadStates(context.Background(), f.store, f.view, testWorkspace, testResource); !errors.Is(err, ErrInvalid) {
		t.Fatalf("over state byte budget = %v", err)
	}
}
