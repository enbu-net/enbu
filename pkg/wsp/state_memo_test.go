package wsp

import (
	"context"
	"sync/atomic"
	"testing"

	"github.com/enbu-net/enbu/pkg/storage"
	"github.com/opencontainers/go-digest"
)

func TestStatesVerifyOnlyRevisionsNotSeenBefore(t *testing.T) {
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
	second := f.publish(t, f.state(f.alice, first), f.alice, "two")
	if sv, err := LoadStates(ctx, store, view, testWorkspace, testResource); err != nil || sv.Graph.Len() != 2 {
		t.Fatalf("first load = %v, %v", sv, err)
	}
	f.publish(t, f.state(f.bob, second), f.bob, "three")
	before := heads.Load()
	sv, err := LoadStates(ctx, store, view, testWorkspace, testResource)
	if err != nil || sv.Graph.Len() != 3 || len(sv.Heads) != 1 {
		t.Fatalf("grown load = %v, %v", sv, err)
	}
	if read := heads.Load() - before; read != 1 {
		t.Fatalf("read %d heads, want only the new one", read)
	}
}

func TestStatesFetchARememberedRevisionStorageNoLongerLists(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newStateFixture(t)
	view, err := Limits{}.LoadControlWith(ctx, f.store, &ControlMemo{}, testWorkspace, f.genesis, nil)
	if err != nil {
		t.Fatal(err)
	}
	first := f.publish(t, f.state(f.alice), f.alice, "one")
	second := f.publish(t, f.state(f.alice, first), f.alice, "two")
	if _, err := LoadStates(ctx, f.store, view, testWorkspace, testResource); err != nil {
		t.Fatal(err)
	}
	// A compaction deletes the first revision; its child still names it.
	if err := f.store.Delete(ctx, storage.KindState, storage.StateScope(testWorkspace, testResource), first); err != nil {
		t.Fatal(err)
	}
	sv, err := LoadStates(ctx, f.store, view, testWorkspace, testResource)
	if err != nil {
		t.Fatal(err)
	}
	if _, kept := sv.States[first]; kept || sv.States[second] == nil {
		t.Fatalf("view after deletion holds %v", sv.Graph.Len())
	}
}

// A remembered revision counts again only while the view holds the Control it
// names: a view of another branch, which lacks it, verifies the revision from
// storage. Its author's signature checks only against that Control, so with
// it in the view the remembered answer is what verifying again would give;
// whether the author is still a member is decided per view afterwards
// (AuthorIsCurrent), never remembered.
func TestStatesVerifyARememberedRevisionWhoseControlTheViewLacks(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newStateFixture(t)
	var heads atomic.Int64
	store := countingStore(f.store, &heads)
	memo := &ControlMemo{}
	view, err := Limits{}.LoadControlWith(ctx, store, memo, testWorkspace, f.genesis, nil)
	if err != nil {
		t.Fatal(err)
	}
	rev := f.publish(t, f.state(f.bob), f.bob, "one")
	if _, err := LoadStates(ctx, store, view, testWorkspace, testResource); err != nil {
		t.Fatal(err)
	}
	st, size, ok := memo.revision(rev)
	if !ok {
		t.Fatal("the revision was not remembered")
	}
	// The same revision remembered as naming a Control this view lacks.
	other := *st
	other.Control = digest.SHA384.FromString("a Control of another branch")
	memo.putRevision(&other, size)
	// A new head changes the listing, so the view is built again.
	f.publish(t, f.state(f.alice), f.alice, "two")
	before := heads.Load()
	sv, err := LoadStates(ctx, store, view, testWorkspace, testResource)
	if err != nil {
		t.Fatal(err)
	}
	if read := heads.Load() - before; read != 2 {
		t.Fatalf("read %d heads, want the new one and the revision verified again", read)
	}
	if got := sv.States[rev]; got == nil || got.Control != f.headHash {
		t.Fatalf("view holds %+v, want the revision as storage has it", got)
	}
}
