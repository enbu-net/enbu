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
