package artifact

import (
	"errors"
	"testing"
)

func TestCoverageRejectsPartialCommitAndChangedEdges(t *testing.T) {
	t.Parallel()
	buildProofs := func(edits ...Change) []Proof {
		t.Helper()
		var r Register
		if err := r.ApplyVerified(Digest{1}, changes(edit(1, nil))); err != nil {
			t.Fatal(err)
		}
		if err := r.ApplyVerified(Digest{2}, changes(edits...)); err != nil {
			t.Fatal(err)
		}
		return r.Proofs()
	}
	before := buildProofs(edit(1, nil, 1), edit(2, nil))
	for _, after := range [][]Proof{buildProofs(edit(1, nil, 1)), buildProofs(edit(1, nil), edit(2, nil))} {
		if _, err := CheckCoverage(before, after); !errors.Is(err, ErrIncompleteCut) {
			t.Fatal(err)
		}
	}
	if missing, err := CheckCoverage(before, before[:1]); err != nil || len(missing) != 1 || missing[0] != (Digest{2}) {
		t.Fatal(missing, err)
	}
}

func TestReplayWithPinnedBaseAndMissingParent(t *testing.T) {
	t.Parallel()
	var r Register
	if err := r.ApplyVerified(Digest{1}, changes(edit(1, nil))); err != nil {
		t.Fatal(err)
	}
	queue := map[Digest]*Changes{
		{2}: changes(edit(1, nil, 1)), {3}: changes(edit(1, nil, 2), edit(2, nil, 9)), {4}: changes(edit(1, nil, 3)),
	}
	if err := r.Replay(queue); err != nil {
		t.Fatal(err)
	}
	if !r.applied[Digest{2}] || r.applied[Digest{3}] || r.applied[Digest{4}] {
		t.Fatal("wrong pending set")
	}
}

func TestRecoveryProofBindsEveryAttempt(t *testing.T) {
	t.Parallel()
	var r Register
	c := changes(edit(1, nil), edit(2, nil))
	id := Digest{3}
	for _, origins := range [][]Digest{{}, {{}}, {{1}, {1}}, {{2}, {1}}, {id}} {
		c.Origins = origins
		if err := r.ApplyVerified(id, c); !errors.Is(err, ErrInvalid) {
			t.Fatalf("accepted invalid origins %v", origins)
		}
	}
	c.Origins = []Digest{{1}, {2}}
	if err := r.ApplyVerified(id, c); err != nil {
		t.Fatal(err)
	}
	for _, old := range c.Origins {
		parent, err := r.ResolveParent(Version{Commit: old, Artifact: ID{2}})
		if err != nil || parent.Commit != id {
			t.Fatal(parent, err)
		}
	}
	before := r.Proofs()
	r.origins[id] = c.Origins[1:]
	if _, err := CheckCoverage(before, r.Proofs()); !errors.Is(err, ErrIncompleteCut) {
		t.Fatal(err)
	}
}

func TestReplayCycleCannotPartiallyAdvanceRegister(t *testing.T) {
	t.Parallel()
	var r Register
	queue := map[Digest]*Changes{
		{1}: changes(edit(1, nil)),
		{2}: changes(edit(2, nil, 3)),
		{3}: changes(edit(2, nil, 2)),
	}
	if err := r.Replay(queue); !errors.Is(err, ErrDependency) || len(r.applied) != 0 {
		t.Fatal("advanced a cyclic batch", err, r.applied)
	}
}

func TestReceiptSnapshotIsDetached(t *testing.T) {
	t.Parallel()
	var r Register
	c := changes(edit(1, nil), edit(2, nil))
	c.Origins = []Digest{{1}, {2}}
	id := Digest{3}
	if err := r.ApplyVerified(id, c); err != nil {
		t.Fatal(err)
	}
	receipts := r.Receipts()
	next, err := ReplayReceipts(receipts)
	if err != nil || !next.Imported(Digest{1}) {
		t.Fatal("lost origin on replay", err)
	}
	receipts[0].Origins[0] = Digest{9}
	if !r.Imported(Digest{1}) || !next.Imported(Digest{1}) {
		t.Fatal("caller mutated register")
	}
	receipts[0].Origins = c.Origins[1:]
	if _, err := ReplayReceipts(receipts); !errors.Is(err, ErrInvalid) {
		t.Fatal("accepted inconsistent attempts", err)
	}
	receipts[1].Origins = c.Origins[1:]
	candidates := []Candidate{{Version: receipts[0].Version}, {Version: receipts[1].Version}}
	if _, _, err := r.PlanBaseline(receipts, candidates); !errors.Is(err, ErrInvalid) {
		t.Fatal("changed pinned origin", err)
	}
}
