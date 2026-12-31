package merge

import (
	"slices"
	"strings"
)

// SafeText offers a line merge only when its alignment is unambiguous.
// When all three line counts agree, an in-place edit is another possible
// interpretation. The positional and diff3 results must agree in that case.
func SafeText(base, a, b string) (string, bool) {
	out, ok := Text(base, a, b)
	if !ok || a == b || base == a || base == b {
		return out, ok
	}
	// Use the same bounded region as Text, keeping common ends intact.
	first := commonLinePrefix(base, a, b)
	end, endA, endB := commonLineSuffix(base, a, b, first)
	old, left, right := lines(base[first:end]), lines(a[first:endA]), lines(b[first:endB])
	if len(old) == len(left) && len(old) == len(right) {
		fixed, agreed := mergePart(old, left, right)
		if !agreed || strings.Join(fixed, "") != out[first:len(out)-(len(base)-end)] {
			return "", false
		}
	}
	if ambiguous(old, left) || ambiguous(old, right) {
		return "", false
	}
	return out, true
}

type alignment struct {
	length   int
	multiple bool
}

// Two ways to skip unmatched lines do not by themselves make an alignment
// ambiguous. If the diagonal subproblem has the same optimum as both skips,
// that optimum is common to both. Matching the current pair or skipping
// one of its endpoints, on the other hand, gives distinct alignments.
func bestAlignment(equal bool, down, right, diagonal alignment) alignment {
	switch {
	case equal:
		length := diagonal.length + 1
		return alignment{length, diagonal.multiple || down.length == length || right.length == length}
	case down.length > right.length:
		return down
	case down.length < right.length:
		return right
	default:
		return alignment{down.length, down.multiple || right.multiple || diagonal.length < down.length}
	}
}

// The longest-common-subsequence check needs only two rows. The ordinary
// case of distinct, consistently ordered matching lines takes linear time.
func ambiguous(a, b []string) bool {
	left, right := lineIDs(a, b)
	if orderedMatches(left, right) {
		return false
	}
	next := make([]alignment, len(right)+1)
	row := make([]alignment, len(next))
	for _, l := range slices.Backward(left) {
		for j, r := range slices.Backward(right) {
			row[j] = bestAlignment(l == r, next[j], row[j+1], next[j+1])
		}
		next, row = row, next
	}
	return next[0].multiple
}

func orderedMatches(left, right []int) bool {
	at := make([]int, len(left)+len(right))
	for i, id := range right {
		if at[id] == 0 {
			at[id] = i + 1
		} else {
			at[id] = -1
		}
	}
	last := 0
	for _, id := range left {
		if at[id] != 0 {
			if at[id] <= last {
				return false
			}
			last = at[id]
		}
	}
	return true
}
