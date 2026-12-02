package wsp

import (
	"context"
	"sync/atomic"
	"testing"

	"github.com/enbu-net/enbu/pkg/storage"
	"github.com/enbu-net/enbu/pkg/storage/storagetest"
	digest "github.com/opencontainers/go-digest"
)

// countingStore counts the heads read through it.
func countingStore(s storage.Store, heads *atomic.Int64) storage.Store {
	return storagetest.Wrap(s, storagetest.Hooks{
		FetchHead: func(ctx context.Context, next storage.Store, kind storage.Kind, scope string, rev digest.Digest) ([]byte, error) {
			heads.Add(1)
			return next.FetchHead(ctx, kind, scope, rev)
		},
	})
}

func TestControlMemoReusesAViewWhileTheListingStays(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	base, alice, genesis := workspace(t)
	var heads atomic.Int64
	store := countingStore(base, &heads)
	memo := &ControlMemo{}
	first, err := Limits{}.LoadControlWith(ctx, store, memo, testWorkspace, genesis, nil)
	if err != nil {
		t.Fatal(err)
	}
	before := heads.Load()
	again, err := Limits{}.LoadControlWith(ctx, store, memo, testWorkspace, genesis, nil)
	if err != nil {
		t.Fatal(err)
	}
	if again != first || heads.Load() != before {
		t.Fatalf("same listing built a new view (%d more heads read)", heads.Load()-before)
	}
	// Another checkpoint is another view: what a device accepted decides
	// which branch of a fork it keeps.
	accepted, err := Limits{}.LoadControlWith(ctx, store, memo, testWorkspace, genesis, []digest.Digest{genesis})
	if err != nil || accepted == first {
		t.Fatalf("a different checkpoint reused the view: %v", err)
	}
	bob := newActor(t, false)
	v := addMember(t, base, genesis, alice, bob)
	grown, err := Limits{}.LoadControlWith(ctx, store, memo, testWorkspace, genesis, nil)
	if err != nil {
		t.Fatal(err)
	}
	if head, err := grown.Head(); err != nil || head.Digest != v.Digest {
		t.Fatalf("a new Control was not loaded: %v, %v", head, err)
	}
}

func TestControlMemoKeepsAFewViews(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	store, alice, genesis := workspace(t)
	memo := &ControlMemo{}
	for range controlMemoSize + 3 {
		addMember(t, store, genesis, alice, newActor(t, false))
		if _, err := (Limits{}).LoadControlWith(ctx, store, memo, testWorkspace, genesis, nil); err != nil {
			t.Fatal(err)
		}
	}
	if len(memo.entries) != controlMemoSize {
		t.Fatalf("memo keeps %d views, want %d", len(memo.entries), controlMemoSize)
	}
}

func TestStatesOnARememberedViewAreRememberedUntilTheListingChanges(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newStateFixture(t)
	var heads atomic.Int64
	store := countingStore(f.store, &heads)
	view, err := Limits{}.LoadControlWith(ctx, store, &ControlMemo{}, testWorkspace, f.genesis, nil)
	if err != nil {
		t.Fatal(err)
	}
	first := f.publish(t, f.state(f.alice), f.alice, "one")
	sv, err := LoadStates(ctx, store, view, testWorkspace, testResource)
	if err != nil || sv.Graph.Len() != 1 {
		t.Fatalf("first load = %v, %v", sv, err)
	}
	sv.Compacted = Compacted{} // a caller fills this in; the memo must not see it
	before := heads.Load()
	again, err := LoadStates(ctx, store, view, testWorkspace, testResource)
	if err != nil || again.Graph.Len() != 1 || heads.Load() != before {
		t.Fatalf("unchanged listing read %d heads again: %v", heads.Load()-before, err)
	}
	if again == sv {
		t.Fatal("the memo handed out the caller's own view")
	}
	f.publish(t, f.state(f.bob, first), f.bob, "two")
	grown, err := LoadStates(ctx, store, view, testWorkspace, testResource)
	if err != nil || grown.Graph.Len() != 2 {
		t.Fatalf("a new revision was not loaded: %v, %v", grown, err)
	}
	// A view LoadControl built without a memo remembers nothing.
	if f.view.memo != nil {
		t.Fatal("a view without a memo carries one")
	}
}

// failingOnce makes the next read of head only return storage.ErrNotFound
// while fail is set, as a registry does for a manifest it lists before it
// serves it.
func failingOnce(s storage.Store, only digest.Digest, fail *atomic.Bool) storage.Store {
	return storagetest.Wrap(s, storagetest.Hooks{
		FetchHead: func(ctx context.Context, next storage.Store, kind storage.Kind, scope string, rev digest.Digest) ([]byte, error) {
			if rev == only && fail.CompareAndSwap(true, false) {
				return nil, storage.ErrNotFound
			}
			return next.FetchHead(ctx, kind, scope, rev)
		},
	})
}

func TestControlMemoForgetsAViewMissingAListedControl(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	base, alice, genesis := workspace(t)
	v := addMember(t, base, genesis, alice, newActor(t, false))
	var fail atomic.Bool
	store := failingOnce(base, v.Digest, &fail)
	memo := &ControlMemo{}
	fail.Store(true)
	partial, err := Limits{}.LoadControlWith(ctx, store, memo, testWorkspace, genesis, nil)
	if err != nil {
		t.Fatal(err)
	}
	if head, err := partial.Head(); err != nil || head.Digest == v.Digest {
		t.Fatalf("the unavailable Control was loaded: %v, %v", head, err)
	}
	full, err := Limits{}.LoadControlWith(ctx, store, memo, testWorkspace, genesis, nil)
	if err != nil {
		t.Fatal(err)
	}
	if head, err := full.Head(); err != nil || head.Digest != v.Digest {
		t.Fatalf("the memo kept a view missing a Control: %v, %v", head, err)
	}
}

func TestStatesMissingARevisionAreNotRemembered(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newStateFixture(t)
	one := f.publish(t, f.state(f.alice), f.alice, "one")
	var fail atomic.Bool
	store := failingOnce(f.store, one, &fail)
	view, err := Limits{}.LoadControlWith(ctx, store, &ControlMemo{}, testWorkspace, f.genesis, nil)
	if err != nil {
		t.Fatal(err)
	}
	fail.Store(true)
	sv, err := LoadStates(ctx, store, view, testWorkspace, testResource)
	if err != nil || sv.Graph.Len() != 0 {
		t.Fatalf("first load = %v, %v", sv, err)
	}
	again, err := LoadStates(ctx, store, view, testWorkspace, testResource)
	if err != nil || again.Graph.Len() != 1 {
		t.Fatalf("the memo kept a view missing a revision: %v, %v", again, err)
	}
}

func TestEachDeviceVerifiesTheControlsItReads(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	store, alice, genesis := workspace(t)
	v := addMember(t, store, genesis, alice, newActor(t, false))
	one, other := &ControlMemo{}, &ControlMemo{}
	if _, err := (Limits{}).LoadControlWith(ctx, store, one, testWorkspace, genesis, nil); err != nil {
		t.Fatal(err)
	}
	if one.verifieds().control(v.Digest) == nil {
		t.Fatal("the device that read the Control does not remember verifying it")
	}
	if other.verifieds().control(v.Digest) != nil {
		t.Fatal("another device takes the Control as verified without reading it")
	}
}
