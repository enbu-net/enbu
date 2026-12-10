package wsp

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/enbu-net/enbu/pkg/storage"
	digest "github.com/opencontainers/go-digest"
)

func (f stateFixture) compaction(floor digest.Digest, removed ...digest.Digest) Compaction {
	return Compaction{Workspace: testWorkspace, Resource: testResource, Floor: floor, Removed: removed}
}

func (f stateFixture) publishCompaction(t *testing.T, c Compaction) digest.Digest {
	t.Helper()
	blob, err := EncodeCompaction(c)
	if err != nil {
		t.Fatal(err)
	}
	rev := digest.SHA384.FromBytes(blob)
	if err := f.store.Publish(context.Background(), storage.Object{Kind: storage.KindCompaction, Scope: c.Scope(), Rev: rev, Head: blob}); err != nil {
		t.Fatal(err)
	}
	return rev
}

// listCompactions publishes the Control by which lists records for resource.
func (f stateFixture) listCompactions(t *testing.T, by actor, resource string, records ...digest.Digest) (*Verified, error) {
	t.Helper()
	return UpdateControl(context.Background(), f.store, load(t, f.store, f.genesis), by.signer, func(c *Control) error {
		*c = c.WithEnv(resource)
		c.SetCompactionRecords(resource, records)
		return nil
	})
}

func TestCompactionsComeFromTheControl(t *testing.T) {
	t.Parallel()
	f := newStateFixture(t)
	a, b := digest.SHA384.FromString("a"), digest.SHA384.FromString("b")
	listed := f.publishCompaction(t, f.compaction(a, b))
	f.publishCompaction(t, f.compaction(a, digest.SHA384.FromString("c")))
	head, _ := f.view.Head()
	if records, err := LoadCompactions(context.Background(), f.store, head, testWorkspace, testResource); err != nil || len(records) != 0 {
		t.Fatalf("records no Control lists = %v, %v", records, err)
	}
	// A member cannot put a record in force.
	if _, err := f.listCompactions(t, f.bob, testResource, listed); err == nil {
		t.Fatal("a member listed a compaction record")
	}
	head, err := f.listCompactions(t, f.alice, testResource, listed, digest.SHA384.FromString("deleted"))
	if err != nil {
		t.Fatal(err)
	}
	records, err := LoadCompactions(context.Background(), f.store, head, testWorkspace, testResource)
	if err != nil {
		t.Fatal(err)
	}
	// A listed record storage no longer serves excuses nothing.
	if len(records) != 1 || records[0].Digest != listed || records[0].Removed[0] != b {
		t.Fatalf("records = %+v, want only the listed one", records)
	}
	// Another resource's records are not this one's.
	other, err := LoadCompactions(context.Background(), f.store, head, testWorkspace, "secrets/other")
	if err != nil || len(other) != 0 {
		t.Fatalf("other resource records = %v, %v", other, err)
	}
	// Ordinary Control changes keep the records in force.
	carol := newActor(t, false)
	if next := addMember(t, f.store, f.genesis, f.alice, carol); !slices.Equal(next.CompactionRecords(testResource), head.CompactionRecords(testResource)) {
		t.Fatalf("records after a member change = %v", next.CompactionRecords(testResource))
	}
}

func TestCompactionValidation(t *testing.T) {
	t.Parallel()
	f := newStateFixture(t)
	a, b := digest.SHA384.FromString("a"), digest.SHA384.FromString("b")
	for name, c := range map[string]Compaction{
		"nothing removed": f.compaction(a),
		"removes floor":   f.compaction(a, a),
		"duplicate":       f.compaction(a, b, b),
	} {
		if _, err := EncodeCompaction(c); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: %v", name, err)
		}
	}
	blob, err := EncodeCompaction(f.compaction(a, b))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := DecodeCompaction(testWorkspace, "secrets/other", digest.SHA384.FromBytes(blob), blob); !errors.Is(err, ErrInvalid) {
		t.Errorf("record of another resource: %v", err)
	}
	if _, err := DecodeCompaction(testWorkspace, testResource, digest.SHA384.FromString("x"), blob); !errors.Is(err, ErrInvalid) {
		t.Errorf("record under another name: %v", err)
	}
	if _, err := DecodeCompaction(testWorkspace, testResource, digest.SHA384.FromBytes(blob), blob); err != nil {
		t.Errorf("valid record: %v", err)
	}
}

func TestControlCompactionsValidation(t *testing.T) {
	t.Parallel()
	f := newStateFixture(t)
	head, _ := f.view.Head()
	a, b := digest.SHA384.FromString("a"), digest.SHA384.FromString("b")
	for name, sets := range map[string][]CompactionSet{
		"no resource": {{Records: []digest.Digest{a}}},
		"no records":  {{Resource: testResource}},
		"unsorted":    {{Resource: testResource, Records: []digest.Digest{max(a, b), min(a, b)}}},
		"duplicate":   {{Resource: testResource, Records: []digest.Digest{a, a}}},
		"resources":   {{Resource: "z", Records: []digest.Digest{a}}, {Resource: "a", Records: []digest.Digest{a}}},
		"bad digest":  {{Resource: testResource, Records: []digest.Digest{"sha256:nope"}}},
	} {
		c := head.Control
		c.Compactions = sets
		if err := c.Validate(); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: %v", name, err)
		}
	}
	var c Control
	c.SetCompactionRecords("z", []digest.Digest{b, a, a})
	c.SetCompactionRecords("a", []digest.Digest{a})
	c.SetCompactionRecords("m", nil)
	if len(c.Compactions) != 2 || c.Compactions[0].Resource != "a" || len(c.CompactionRecords("z")) != 2 {
		t.Fatalf("compactions = %+v", c.Compactions)
	}
	c.SetCompactionRecords("a", nil)
	c.SetCompactionRecords("z", nil)
	if c.Compactions != nil {
		t.Fatalf("compactions after removing all = %+v", c.Compactions)
	}
}

// graphOf builds a graph from revision -> parents.
func graphOf(revs map[string][]string) (*Graph, map[string]digest.Digest) {
	// ids also names parents that are not in the graph, such as removed
	// revisions.
	ids := map[string]digest.Digest{}
	for name, parents := range revs {
		ids[name] = digest.SHA384.FromString(name)
		for _, p := range parents {
			ids[p] = digest.SHA384.FromString(p)
		}
	}
	g := NewGraph()
	for name, parents := range revs {
		var ps []digest.Digest
		for _, p := range parents {
			ps = append(ps, digest.SHA384.FromString(p))
		}
		g.Add(ids[name], ps)
	}
	return g, ids
}

func TestComputeExcusesThroughLaterCompactions(t *testing.T) {
	t.Parallel()
	// History old <- f1 <- f2 <- head. A first compaction kept f1 and removed
	// old; a second kept f2 and removed f1. A device that accepted old must be
	// excused through both.
	g, _ := graphOf(map[string][]string{"f2": {"f1"}, "head": {"f2"}})
	old, f1, f2 := digest.SHA384.FromString("old"), digest.SHA384.FromString("f1"), digest.SHA384.FromString("f2")
	first := &VerifiedCompaction{Floor: f1, Removed: []digest.Digest{old}}
	second := &VerifiedCompaction{Floor: f2, Removed: []digest.Digest{f1}}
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
	t.Parallel()
	g, ids := graphOf(map[string][]string{"f1": {"old"}, "f2": {"mid"}, "head": {"f2"}})
	first := &VerifiedCompaction{Floor: ids["f1"], Removed: []digest.Digest{ids["old"]}}
	second := &VerifiedCompaction{Floor: ids["f2"], Removed: []digest.Digest{ids["f1"], ids["mid"]}}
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

// Any revision no record removes is merged, also one built on missing
// history. One the record removes is not, though it is still there.
func TestMergeable(t *testing.T) {
	t.Parallel()
	g, ids := graphOf(map[string][]string{"base": {"old"}, "floor": {"base"}, "late": {"base"}, "stale": {"gone"}})
	first := &VerifiedCompaction{Floor: ids["base"], Removed: []digest.Digest{ids["old"]}}
	second := &VerifiedCompaction{Floor: ids["floor"], Removed: []digest.Digest{ids["base"]}}
	c := Compute([]*VerifiedCompaction{first, second}, g)
	if !c.Mergeable(ids["floor"]) || !c.Mergeable(ids["late"]) || !c.Mergeable(ids["stale"]) {
		t.Fatal("a revision no record removes cannot be merged")
	}
	if c.Mergeable(ids["base"]) {
		t.Fatal("a removed revision can be merged")
	}
}

// A compaction lists what the records it read excuse and replaces them, so a
// device offline across every compaction is still excused by its records.
func TestConsolidateReplacesCountedRecords(t *testing.T) {
	t.Parallel()
	// old <- f1 <- mid <- f2 <- head. Two earlier compactions removed old (floor
	// f1) and older (floor old, excused through the first). This one keeps f2
	// and head and removes f1 and mid.
	g, ids := graphOf(map[string][]string{"f1": {"old"}, "mid": {"f1"}, "f2": {"mid"}, "head": {"f2"}})
	older := &VerifiedCompaction{Floor: ids["old"], Removed: []digest.Digest{digest.SHA384.FromString("older")}, Digest: digest.SHA384.FromString("r-older")}
	first := &VerifiedCompaction{Floor: ids["f1"], Removed: []digest.Digest{ids["old"]}, Digest: digest.SHA384.FromString("r-first")}
	// Its floor is neither shown nor excused: it counts for nothing and stays.
	stray := &VerifiedCompaction{Floor: digest.SHA384.FromString("elsewhere"), Removed: []digest.Digest{digest.SHA384.FromString("other")}, Digest: digest.SHA384.FromString("r-stray")}
	kept := map[digest.Digest]bool{ids["f2"]: true, ids["head"]: true}
	list, replaced := Consolidate([]*VerifiedCompaction{older, first, stray}, g, kept, []digest.Digest{ids["f1"], ids["mid"]})
	want := []digest.Digest{digest.SHA384.FromString("older"), ids["old"], ids["f1"], ids["mid"]}
	sortDigests(want)
	if !slices.Equal(list, want) {
		t.Fatalf("list = %v, want %v", list, want)
	}
	wantReplaced := []digest.Digest{older.Digest, first.Digest}
	sortDigests(wantReplaced)
	if !slices.Equal(replaced, wantReplaced) {
		t.Fatalf("replaced = %v, want %v", replaced, wantReplaced)
	}

	// The new records alone excuse what the replaced ones did once their
	// deletions are done.
	after, _ := graphOf(map[string][]string{"head": {"f2"}})
	after.Add(ids["f2"], []digest.Digest{ids["mid"]})
	next := &VerifiedCompaction{Floor: ids["f2"], Removed: list}
	c := Compute([]*VerifiedCompaction{next, stray}, after)
	for _, d := range []digest.Digest{digest.SHA384.FromString("older"), ids["old"], ids["f1"], ids["mid"]} {
		if !c.Excuses(d) {
			t.Fatalf("%s is no longer excused", d)
		}
	}
}

// A concurrent compaction with a higher floor lists a revision this one keeps,
// and may still be deleting it: its record must stay to excuse that revision.
func TestConsolidateKeepsARecordListingAKeptRevision(t *testing.T) {
	t.Parallel()
	g, ids := graphOf(map[string][]string{"low": {"old"}, "high": {"low"}, "head": {"high"}})
	other := &VerifiedCompaction{Floor: ids["high"], Removed: []digest.Digest{ids["low"]}, Digest: digest.SHA384.FromString("r-other")}
	kept := map[digest.Digest]bool{ids["low"]: true, ids["high"]: true, ids["head"]: true}
	list, replaced := Consolidate([]*VerifiedCompaction{other}, g, kept, []digest.Digest{ids["old"]})
	if len(replaced) != 0 {
		t.Fatalf("replaced %v", replaced)
	}
	if !slices.Equal(list, []digest.Digest{ids["old"]}) {
		t.Fatalf("list = %v", list)
	}
}

// A floor kept again may count only through the record added while it
// counted: that record stays beside the new one.
func TestConsolidateKeepsARecordWhoseFloorItKeeps(t *testing.T) {
	t.Parallel()
	g, ids := graphOf(map[string][]string{"floor": {"old"}, "aside": {"floor"}})
	first := &VerifiedCompaction{Floor: ids["floor"], Removed: []digest.Digest{ids["old"]}, Digest: digest.SHA384.FromString("r-first")}
	kept := map[digest.Digest]bool{ids["floor"]: true}
	list, replaced := Consolidate([]*VerifiedCompaction{first}, g, kept, []digest.Digest{ids["aside"]})
	if len(replaced) != 0 {
		t.Fatalf("replaced %v", replaced)
	}
	want := []digest.Digest{ids["old"], ids["aside"]}
	sortDigests(want)
	if !slices.Equal(list, want) {
		t.Fatalf("list = %v, want %v", list, want)
	}
}

func TestRecordsFor(t *testing.T) {
	t.Parallel()
	for n, want := range map[int]int{0: 0, 1: 1, MaxCompactionRemoved: 1, MaxCompactionRemoved + 1: 2} {
		if got := RecordsFor(n); got != want {
			t.Errorf("RecordsFor(%d) = %d, want %d", n, got, want)
		}
	}
}

func TestAboveFloors(t *testing.T) {
	t.Parallel()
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
	t.Parallel()
	cps := &Checkpoint{}
	g, ids := graphOf(map[string][]string{"old": nil})
	if _, err := cps.AcceptStates(testResource, g, nil, []digest.Digest{ids["old"]}, d("control")); err != nil {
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
	if _, err := cps.AcceptStates(testResource, later, excused, []digest.Digest{lids["head"]}, d("control")); err != nil {
		t.Fatal(err)
	}
	if got := cps.States[testResource].Heads; len(got) != 1 || got[0] != lids["head"] {
		t.Fatalf("accepted = %v", got)
	}
}

func TestPublishedStatePreservesCompactionFloor(t *testing.T) {
	t.Parallel()
	floor, removed, late, next := digest.SHA384.FromString("floor"), digest.SHA384.FromString("removed"), digest.SHA384.FromString("late"), digest.SHA384.FromString("next")
	floorState := &VerifiedState{Digest: floor, Parents: []digest.Digest{removed}}
	lateState := &VerifiedState{Digest: late, Parents: []digest.Digest{removed}}
	sv := &StateView{Graph: NewGraph(), States: map[digest.Digest]*VerifiedState{floor: floorState, late: lateState},
		Compacted: Compacted{Floors: []digest.Digest{floor}, Removed: map[digest.Digest]bool{removed: true}}}
	sv.Graph.Add(floor, floorState.Parents)
	sv.Graph.Add(late, lateState.Parents)
	after := sv.With(&VerifiedState{Digest: next, Parents: []digest.Digest{floor}})
	if !after.Compacted.Excuses(removed) {
		t.Fatal("published view lost the compaction record")
	}
	if after.Compacted.AboveFloors(after.Graph, late) {
		t.Fatal("published view trusts a late head below the compaction floor")
	}
	if !after.Compacted.AboveFloors(after.Graph, next) {
		t.Fatal("published view rejects the new head above the floor")
	}
}
