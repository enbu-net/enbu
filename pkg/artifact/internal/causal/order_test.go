package causal

import (
	"cmp"
	"slices"
	"testing"
)

func TestOrderIndependentOfListingAndRepeatedParents(t *testing.T) {
	t.Parallel()
	for _, parents := range []map[int][]int{
		{1: nil, 2: nil, 3: {1, 2}, 4: {2}, 5: {4, 3}, 6: {9}, 7: {1, 6}},
		{7: {6, 1, 6}, 6: {9}, 5: {3, 4}, 4: {2, 2}, 3: {2, 1, 2}, 2: nil, 1: nil},
	} {
		ready, ok := Order(parents, cmp.Compare[int])
		if !ok || !slices.Equal(ready, []int{1, 2, 3, 4, 5}) {
			t.Fatal("unexpected plan", ready, ok)
		}
	}
}

func TestClosedCycleRejectsWholePlan(t *testing.T) {
	t.Parallel()
	ready, ok := Order(map[int][]int{1: nil, 2: {3}, 3: {2}, 4: {5}}, cmp.Compare[int])
	if ok || len(ready) != 0 {
		t.Fatal("accepted partial cyclic plan", ready)
	}
}
