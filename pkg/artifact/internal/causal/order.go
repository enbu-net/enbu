// Package causal plans replay using only commit IDs and their unresolved
// parents. The caller verifies each commit and applies the resulting order.
package causal

import (
	"maps"
	"slices"
)

// Order returns the available commits, parents before children. A reference
// outside the input leaves its child and all descendants pending. A closed
// cycle invalidates the plan before the caller advances any part of its state.
func Order[K comparable](parents map[K][]K, compare func(K, K) int) ([]K, bool) {
	waiting := make(map[K]int, len(parents))
	children := make(map[K][]K)
	ready := make([]K, 0, len(parents))
	var missing []K
	// Stable insertion into every child list makes the plan independent of
	// listing order, parent order and repeated edges in multi-artifact edits.
	for _, id := range slices.SortedFunc(maps.Keys(parents), compare) {
		refs := parents[id]
		if len(refs) == 0 {
			ready = append(ready, id)
			continue
		}
		waiting[id] = len(refs)
		for _, ref := range refs {
			if _, ok := parents[ref]; !ok {
				missing = append(missing, id)
				continue
			}
			children[ref] = append(children[ref], id)
		}
	}
	for i := 0; i < len(ready); i++ {
		for _, child := range children[ready[i]] {
			waiting[child]--
			if waiting[child] == 0 {
				delete(waiting, child)
				ready = append(ready, child)
			}
		}
	}
	for i := 0; i < len(missing); i++ {
		id := missing[i]
		if _, ok := waiting[id]; ok {
			delete(waiting, id)
			missing = append(missing, children[id]...)
		}
	}
	if len(waiting) != 0 {
		return nil, false
	}
	return ready, true
}
