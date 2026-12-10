package protocol

import (
	"slices"
	"testing"
)

// A Control between the one a revision names and the head that does not let
// its author write, whose parent the DAG lacks: Authority cannot tell whether
// that parent gave the right, so it takes the right as lost.
func TestTookRightFailsClosedOnAnUnknownParent(t *testing.T) {
	t.Parallel()
	walk := []string{"c0", "c1", "c2"}
	parents := map[string][]string{"c1": {"missing"}, "c2": {"c1"}}
	writes := map[string]bool{"c0": true, "c2": true}
	a := &Authority{
		Since: func(from, head string) []string {
			i, j := slices.Index(walk, from), slices.Index(walk, head)
			if i < 0 || j < i {
				return nil
			}
			return walk[i : j+1]
		},
		Parents:        func(c string) []string { return parents[c] },
		CountedParents: func(c string) []string { return parents[c] },
		Known:          func(c string) bool { return slices.Contains(walk, c) },
		MayWrite:       func(c, _ string) (bool, error) { return writes[c], nil },
		TakeoverHeads:  func(string) []string { return nil },
	}
	took, lost, err := a.TookRight("c0", "c2", "bob")
	if err != nil || !lost || took != "c1" {
		t.Fatalf("TookRight = %q, %v, %v; want c1, true", took, lost, err)
	}
	if may, err := a.MayWriteBetween("c0", "c2", "bob"); err != nil || may {
		t.Fatalf("MayWriteBetween = %v, %v; want false", may, err)
	}
}

// Carol compacts to bob's revision while Alice takes bob's right on another
// branch; the join inherits Carol's record. The record was added by Carol's
// Control, under which bob's revision counted, so the floor stays, however
// Since orders the Controls.
func TestKeptByCompactionJudgesWhereTheRecordWasAdded(t *testing.T) {
	t.Parallel()
	parents := map[string][]string{"carol": {"c0"}, "alice": {"c0"}, "join": {"carol", "alice"}}
	descends := func(c, from string) bool {
		if c == from {
			return true
		}
		return slices.ContainsFunc(parents[c], func(p string) bool { return p == from || slices.Contains(parents[p], from) })
	}
	order := []string{"c0", "join", "carol", "alice"} // the join before the branches
	writes := map[string]bool{"c0": true, "carol": true}
	records := map[string][]string{"carol": {"rec"}, "join": {"rec"}}
	a := &Authority{
		Since: func(from, head string) []string {
			var out []string
			for _, c := range order {
				if descends(c, from) && descends(head, c) {
					out = append(out, c)
				}
			}
			return out
		},
		Parents:        func(c string) []string { return parents[c] },
		CountedParents: func(c string) []string { return parents[c] },
		Known:          func(string) bool { return true },
		MayWrite:       func(c, _ string) (bool, error) { return writes[c], nil },
		TakeoverHeads:  func(string) []string { return nil },
		Records:        func(c string) []string { return records[c] },
	}
	r := Authored{Rev: "bob-rev", Author: "bob", Control: "c0"}
	floorOf := func(record string) (string, bool) { return "bob-rev", record == "rec" }
	kept, err := a.KeptByCompaction(r, "join", []string{"bob-rev"}, floorOf, func(string) bool { return false })
	if err != nil || !kept {
		t.Fatalf("KeptByCompaction = %v, %v; want true", kept, err)
	}
}

func TestKeptByCompactionJudgesEachRecordApart(t *testing.T) {
	t.Parallel()
	// "early" is added in the Control the floor names, where nothing shows
	// it counted; "late", with the same floor, is added in a child under
	// which it did.
	parents := map[string][]string{"c1": {"c0"}}
	records := map[string][]string{"c0": {"early"}, "c1": {"early", "late"}}
	a := &Authority{
		Since: func(from, head string) []string {
			if from == head {
				return []string{head}
			}
			return []string{from, head}
		},
		Parents:        func(c string) []string { return parents[c] },
		CountedParents: func(c string) []string { return parents[c] },
		Known:          func(string) bool { return true },
		MayWrite:       func(string, string) (bool, error) { return true, nil },
		TakeoverHeads:  func(string) []string { return nil },
		Records:        func(c string) []string { return records[c] },
	}
	r := Authored{Rev: "bob-rev", Author: "bob", Control: "c0"}
	floorOf := func(string) (string, bool) { return "bob-rev", true }
	kept, err := a.KeptByCompaction(r, "c1", []string{"bob-rev"}, floorOf, func(string) bool { return false })
	if err != nil || !kept {
		t.Fatalf("KeptByCompaction = %v, %v; want true", kept, err)
	}
}
