package merge

// uniqueMatch computes the exact traceback on inputs with no repeated line
// IDs. Each common line corresponds to one (i,j) pair. A Fenwick tree gives
// each pair's longest increasing suffix in O(log m).
func uniqueMatch(left, right []int) ([]int, bool) {
	positions, ok := uniquePositions(left, right)
	if !ok {
		return nil, false
	}
	lengths, best := suffixLengths(left, positions, len(right))
	return chooseUniqueMatch(left, positions, lengths, best)
}

func uniquePositions(left, right []int) ([]int, bool) {
	positions := make([]int, len(left)+len(right))
	for j, id := range right {
		if positions[id] != 0 {
			return nil, false
		}
		positions[id] = j + 1
	}
	seen := make([]bool, len(positions))
	for _, id := range left {
		if seen[id] {
			return nil, false
		}
		seen[id] = true
	}
	return positions, true
}

func suffixLengths(left, positions []int, width int) ([]int, int) {
	lengths := make([]int, len(left))
	tree := make([]int, width+1)
	best := 0
	for i := len(left) - 1; i >= 0; i-- {
		p := positions[left[i]]
		if p == 0 {
			continue
		}
		// Reversed right-side index: a prefix query covers j' > j.
		q := width - p + 1
		longest := 0
		for k := q - 1; k > 0; k -= k & -k {
			longest = max(longest, tree[k])
		}
		lengths[i] = longest + 1
		best = max(best, lengths[i])
		for k := q; k < len(tree); k += k & -k {
			tree[k] = max(tree[k], lengths[i])
		}
	}
	return lengths, best
}

// On ties the original DP skips A whenever an optimal alignment can still
// be reached. With unique positions, matching equal lines is strictly
// optimal at that point. The sequence of A indices is therefore
// lexicographically greatest among longest alignments: choose the latest
// eligible A for each remaining length.
func chooseUniqueMatch(left, positions, lengths []int, best int) ([]int, bool) {
	// Buckets are linked in descending A order, with zero as the sentinel.
	heads, next := make([]int, best+1), make([]int, len(left))
	out := make([]int, len(left))
	for i, length := range lengths {
		out[i] = -1
		if length > 0 {
			next[i], heads[length] = heads[length], i+1
		}
	}
	lastI, lastJ := -1, -1
	for remaining := best; remaining > 0; remaining-- {
		found := false
		for cursor := heads[remaining]; cursor != 0; cursor = next[cursor-1] {
			i := cursor - 1
			j := positions[left[i]] - 1
			if i > lastI && j > lastJ {
				out[i], lastI, lastJ, found = j, i, j, true
				break
			}
		}
		if !found {
			return nil, false
		}
	}
	return out, true
}
