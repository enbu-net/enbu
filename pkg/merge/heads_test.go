package merge

import (
	"slices"
	"testing"
)

func TestMergeHeadsFoldsFewHeadsAndMergesManyAtOnce(t *testing.T) {
	t.Parallel()
	for _, n := range []int{2, MaxFoldHeads, MaxFoldHeads + 1} {
		heads := make([]map[string]string, n)
		for i := range heads {
			heads[i] = map[string]string{"A": "1", "B": "base"}
		}
		heads[0]["B"] = "changed"
		var nexts []int
		bases := func(merged []int, next int) ([]map[string]string, error) {
			nexts = append(nexts, next)
			return []map[string]string{{"A": "1", "B": "base"}}, nil
		}
		got, conflicts, err := MergeHeads(heads, bases, nil, nil, nil)
		if err != nil || len(conflicts) != 0 || got["B"] != "changed" || got["A"] != "1" {
			t.Fatalf("%d heads: got %v, conflicts %v, err %v", n, got, conflicts, err)
		}
		if all := slices.Contains(nexts, AllHeads); all != (n > MaxFoldHeads) {
			t.Fatalf("%d heads: asked for the bases of every head: %v", n, all)
		}
	}
}
