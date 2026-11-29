package wsp

import (
	"context"
	"errors"
	"github.com/enbu-net/enbu/pkg/clock"
	"testing"

	"github.com/enbu-net/enbu/pkg/storage"
	digest "github.com/opencontainers/go-digest"
)

func (f stateFixture) compaction(by actor, floor digest.Digest, removed ...digest.Digest) Compaction {
	return Compaction{Workspace: testWorkspace, Resource: testResource, Floor: floor, Removed: removed, Control: f.headHash, Author: by.p.ID}
}

func (f stateFixture) publishCompaction(t *testing.T, c Compaction, by actor) digest.Digest {
	t.Helper()
	blob, err := SignCompaction(c, by.signer)
	if err != nil {
		t.Fatal(err)
	}
	rev := digest.FromBytes(blob)
	if err := f.store.Publish(context.Background(), storage.Object{Kind: storage.KindCompaction, Scope: c.Scope(), Rev: rev, Head: blob}); err != nil {
		t.Fatal(err)
	}
	return rev
}

func TestCompactionNeedsAnAdmin(t *testing.T) {
	f := newStateFixture(t)
	a, b := digest.FromString("a"), digest.FromString("b")
	f.publishCompaction(t, f.compaction(f.alice, a, b), f.alice)
	f.publishCompaction(t, f.compaction(f.bob, a, digest.FromString("c")), f.bob)
	records, err := LoadCompactions(context.Background(), f.store, f.view, testWorkspace, testResource)
	if err != nil {
		t.Fatal(err)
	}
	if len(records) != 1 || records[0].Author != f.alice.p.ID {
		t.Fatalf("records = %+v, want only alice's", records)
	}
	// Another resource's records are not this one's.
	other, err := LoadCompactions(context.Background(), f.store, f.view, testWorkspace, "secrets/other")
	if err != nil || len(other) != 0 {
		t.Fatalf("other resource records = %v, %v", other, err)
	}
}

func TestCompactionValidation(t *testing.T) {
	f := newStateFixture(t)
	a, b := digest.FromString("a"), digest.FromString("b")
	for name, c := range map[string]Compaction{
		"nothing removed": f.compaction(f.alice, a),
		"removes floor":   f.compaction(f.alice, a, a),
		"duplicate":       f.compaction(f.alice, a, b, b),
	} {
		if _, err := SignCompaction(c, f.alice.signer); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if _, err := SignCompaction(f.compaction(f.bob, a, b), f.alice.signer); !errors.Is(err, ErrInvalid) {
		t.Errorf("signed by someone else: %v", err)
	}
	blob, err := SignCompaction(f.compaction(f.alice, a, b), f.alice.signer)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := VerifyCompaction(f.view, testWorkspace, "secrets/other", digest.FromBytes(blob), blob); !errors.Is(err, ErrInvalid) {
		t.Errorf("record of another resource: %v", err)
	}
	if _, err := VerifyCompaction(f.view, testWorkspace, testResource, digest.FromString("x"), blob); !errors.Is(err, ErrInvalid) {
		t.Errorf("record under another name: %v", err)
	}
}

// graphOf builds a graph from revision -> parents.
func graphOf(revs map[string][]string) (*Graph, map[string]digest.Digest) {
	// ids also names parents that are not in the graph, such as removed
	// revisions.
	ids := map[string]digest.Digest{}
	for name, parents := range revs {
		ids[name] = digest.FromString(name)
		for _, p := range parents {
			ids[p] = digest.FromString(p)
		}
	}
	g := NewGraph()
	for name, parents := range revs {
		var ps []digest.Digest
		for _, p := range parents {
			ps = append(ps, digest.FromString(p))
		}
		g.Add(ids[name], ps)
	}
	return g, ids
}

func TestComputeExcusesThroughLaterCompactions(t *testing.T) {
	// History old <- f1 <- f2 <- head. A first compaction kept f1 and removed
	// old; a second kept f2 and removed f1. A device that accepted old must be
	// excused through both.
	g, _ := graphOf(map[string][]string{"f2": {"f1"}, "head": {"f2"}})
	old, f1, f2 := digest.FromString("old"), digest.FromString("f1"), digest.FromString("f2")
	first := &VerifiedCompaction{Compaction: Compaction{Floor: f1, Removed: []digest.Digest{old}}}
	second := &VerifiedCompaction{Compaction: Compaction{Floor: f2, Removed: []digest.Digest{f1}}}
	c := Compute([]*VerifiedCompaction{first, second}, g)
	if !c.Excuses(old) || !c.Excuses(f1) {
		t.Fatalf("excused = %v", c.Removed)
	}
	if len(c.Floors) != 1 || c.Floors[0] != f2 {
		t.Fatalf("floors = %v", c.Floors)
	}

	// Without the second record, old is listed by a record whose floor is gone.
	if c := Compute([]*VerifiedCompaction{first}, g); c.Excuses(old) {
		t.Fatal("a record whose floor storage does not show excused a revision")
	}
}

// A second compaction is deleting the first one's floor f1 and the revision
// mid joining it to its own floor f2. A listing taken in between still shows
// f1, but not mid, so neither f1 nor f2 descends from the other. The removed
// floor must not count, or no head would be above every floor.
func TestComputeIgnoresAFloorBeingDeleted(t *testing.T) {
	g, ids := graphOf(map[string][]string{"f1": {"old"}, "f2": {"mid"}, "head": {"f2"}})
	first := &VerifiedCompaction{Compaction: Compaction{Floor: ids["f1"], Removed: []digest.Digest{ids["old"]}}}
	second := &VerifiedCompaction{Compaction: Compaction{Floor: ids["f2"], Removed: []digest.Digest{ids["f1"], ids["mid"]}}}
	c := Compute([]*VerifiedCompaction{first, second}, g)
	if len(c.Floors) != 1 || c.Floors[0] != ids["f2"] {
		t.Fatalf("floors = %v", c.Floors)
	}
	if !c.AboveFloors(g, ids["head"]) || c.AboveFloors(g, ids["f1"]) {
		t.Fatal("the head is below the floors, or the floor being deleted is above them")
	}
	if !c.Excuses(ids["mid"]) || c.Excuses(ids["f1"]) {
		t.Fatalf("excused = %v", c.Removed)
	}
}

// A revision published while a second compaction ran is below its floor but
// still has its history down to the first floor, so its merge base is known.
// One whose history is gone has none, but no record lists it, so it is still
// merged. One the record removes is not, though it is still there.
func TestMergeable(t *testing.T) {
	g, ids := graphOf(map[string][]string{"base": {"old"}, "floor": {"base"}, "late": {"base"}, "stale": {"gone"}})
	first := &VerifiedCompaction{Compaction: Compaction{Floor: ids["base"], Removed: []digest.Digest{ids["old"]}}}
	second := &VerifiedCompaction{Compaction: Compaction{Floor: ids["floor"], Removed: []digest.Digest{ids["base"]}}}
	c := Compute([]*VerifiedCompaction{first, second}, g)
	if !c.Mergeable(ids["floor"]) || !c.Mergeable(ids["late"]) || !c.Mergeable(ids["stale"]) {
		t.Fatal("a revision no record removes cannot be merged")
	}
	if c.Mergeable(ids["base"]) {
		t.Fatal("a removed revision can be merged")
	}
	if !c.BaseKnown(g, ids["floor"]) || !c.BaseKnown(g, ids["late"]) {
		t.Fatal("the floor or a revision published during the compaction has no known merge base")
	}
	if c.BaseKnown(g, ids["stale"]) {
		t.Fatal("a revision built on missing history has a known merge base")
	}
}

func TestAboveFloors(t *testing.T) {
	g, ids := graphOf(map[string][]string{"floor": nil, "head": {"floor"}, "late": {"gone"}})
	c := Compacted{Floors: []digest.Digest{ids["floor"]}}
	if !c.AboveFloors(g, ids["head"]) || !c.AboveFloors(g, ids["floor"]) {
		t.Fatal("revisions kept by the compaction are below its floor")
	}
	if c.AboveFloors(g, ids["late"]) {
		t.Fatal("a revision built on removed history is above the floor")
	}
	if !(Compacted{}).AboveFloors(g, ids["late"]) {
		t.Fatal("without compaction everything is above the floor")
	}
}

func TestCheckpointExcusesCompactedHeads(t *testing.T) {
	cps := OpenCheckpoints(t.TempDir(), testWorkspace, digest.FromString("genesis"), clock.New())
	g, ids := graphOf(map[string][]string{"old": nil})
	if err := cps.AcceptStates(testResource, g, nil, []digest.Digest{ids["old"]}, d("control")); err != nil {
		t.Fatal(err)
	}
	later, lids := graphOf(map[string][]string{"head": {"old"}})
	if err := cps.CheckStates(testResource, later, nil); !errors.Is(err, ErrRollback) {
		t.Fatalf("a missing accepted head without a record: %v", err)
	}
	excused := func(d digest.Digest) bool { return d == ids["old"] }
	if err := cps.CheckStates(testResource, later, excused); err != nil {
		t.Fatal(err)
	}
	if err := cps.AcceptStates(testResource, later, excused, []digest.Digest{lids["head"]}, d("control")); err != nil {
		t.Fatal(err)
	}
	if got, _ := cps.State(testResource); len(got) != 1 || got[0] != lids["head"] {
		t.Fatalf("accepted = %v", got)
	}
}

func TestPublishedStatePreservesCompactionFloor(t *testing.T) {
	floor, removed, late, next := digest.FromString("floor"), digest.FromString("removed"), digest.FromString("late"), digest.FromString("next")
	floorState := &VerifiedState{Digest: floor, State: State{Parents: []digest.Digest{removed}}}
	lateState := &VerifiedState{Digest: late, State: State{Parents: []digest.Digest{removed}}}
	sv := &StateView{Graph: NewGraph(), States: map[digest.Digest]*VerifiedState{floor: floorState, late: lateState},
		Compacted: Compacted{Floors: []digest.Digest{floor}, Removed: map[digest.Digest]bool{removed: true}}}
	sv.Graph.Add(floor, floorState.Parents)
	sv.Graph.Add(late, lateState.Parents)
	after := sv.With(&VerifiedState{Digest: next, State: State{Parents: []digest.Digest{floor}}})
	if !after.Compacted.Excuses(removed) {
		t.Fatal("published view lost the signed deletion record")
	}
	if after.Compacted.AboveFloors(after.Graph, late) {
		t.Fatal("published view trusts a late head below the compaction floor")
	}
	if !after.Compacted.AboveFloors(after.Graph, next) {
		t.Fatal("published view rejects the new head above the floor")
	}
}
