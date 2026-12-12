package artifact

import (
	"errors"
	"slices"
	"testing"
)

func TestRestoreAndImportOffline(t *testing.T) {
	t.Parallel()
	id := ID{4}
	a, b, c := Version{Artifact: id, Commit: Digest{1}}, Version{Artifact: id, Commit: Digest{2}}, Version{Artifact: id, Commit: Digest{3}}
	live := inline([]byte("current"))
	receipts := []Receipt{{Version: b, Observed: []Version{a}}, {Version: c, Observed: []Version{a}}, {Version: a, Observed: []Version{}}}
	candidates := []Candidate{{Version: b, Value: live}, {Version: c}}
	var r Register
	if err := r.ApplyVerified(a.Commit, changes(edit(4, nil))); err != nil {
		t.Fatal(err)
	}
	if err := r.RestoreBaseline(receipts, candidates); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(r.Heads(id), []Version{b, c}) {
		t.Fatal("baseline lost a concurrent candidate")
	}
	offline := Digest{5}
	if err := r.ApplyVerified(offline, changes(edit(4, live, 1))); err != nil {
		t.Fatal(err)
	}
	if len(r.Heads(id)) != 3 {
		t.Fatal("offline write replaced a candidate outside its base")
	}
	if err := r.RestoreBaseline(receipts, candidates); !errors.Is(err, ErrDependency) || len(r.Heads(id)) != 3 {
		t.Fatal("local pin lost", err)
	}
}

func TestRefuseInvalidCheckpoint(t *testing.T) {
	t.Parallel()
	a := Version{Artifact: ID{1}, Commit: Digest{1}}
	b := Version{Artifact: ID{1}, Commit: Digest{2}}
	var r Register
	reject := func(receipts []Receipt, candidates []Candidate) {
		t.Helper()
		if err := r.RestoreBaseline(receipts, candidates); err == nil || len(r.applied) != 0 {
			t.Fatal("invalid cut changed register")
		}
	}
	first := Receipt{Version: a, Observed: []Version{}}
	reject([]Receipt{first}, nil)
	reject([]Receipt{first, first}, []Candidate{{Version: a}})
	reject([]Receipt{{Version: a, Observed: []Version{b}}, {Version: b, Observed: []Version{a}}}, nil)
	reject([]Receipt{first, {Version: b, Observed: []Version{a}}}, []Candidate{{Version: a}})
	reject([]Receipt{first, {Version: b, Observed: []Version{}}}, []Candidate{{Version: b}, {Version: b}})
}

func TestPlanBaselineKeepsWholeConcurrentCommitForRecovery(t *testing.T) {
	t.Parallel()
	first, late := Digest{1}, Digest{2}
	a, b := ID{1}, ID{2}
	va, vb := Version{Commit: first, Artifact: a}, Version{Commit: first, Artifact: b}
	baseline := []Candidate{{Version: va}, {Version: vb}}
	receipts := []Receipt{{Version: va, Observed: []Version{}}, {Version: vb, Observed: []Version{}}}
	var r Register
	if err := r.ApplyVerified(first, changes(edit(1, nil), edit(2, nil))); err != nil {
		t.Fatal(err)
	}
	if err := r.ApplyVerified(late, changes(edit(1, nil, 1), edit(2, nil, 1))); err != nil {
		t.Fatal(err)
	}
	next, pending, err := r.PlanBaseline(receipts, baseline)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(pending, []Digest{late}) || r.Heads(a)[0].Commit != late || next.Heads(a)[0] != va || next.Heads(b)[0] != vb {
		t.Fatal("cut did not preserve the local branch for recovery")
	}
	partial := Version{Commit: late, Artifact: a}
	receipts = append(receipts, Receipt{Version: partial, Observed: []Version{va}})
	if _, _, err := r.PlanBaseline(receipts, []Candidate{{Version: partial}, {Version: vb}}); !errors.Is(err, ErrInvalid) {
		t.Fatal("partial Commit in cut", err)
	}
}
