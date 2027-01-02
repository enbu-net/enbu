package merge

import (
	"slices"
	"strings"
)

// SafeText offers a line merge only when its alignment is unambiguous.
// When all three line counts agree, an in-place edit is another possible
// interpretation. The positional and diff3 results must agree in that case.
// Text only compares the lines between the ends all three share, but the
// alignment must be unique over the whole file: an inserted line equal to a
// shared one next to it can otherwise be taken for the shared line.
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
	whole := lines(base)
	if !unambiguous(whole, lines(a)) || !unambiguous(whole, lines(b)) {
		return "", false
	}
	return out, true
}

// unambiguous reports that a and b have exactly one longest alignment. A
// region with more lines than Text compares is not searched, and is refused.
func unambiguous(a, b []string) bool {
	left, right := alignmentRegion(a, b)
	return len(left) <= maxTextLines && len(right) <= maxTextLines && !ambiguous(left, right)
}

// alignmentRegion drops shared ends only up to a line that occurs once in each
// file. Every longest alignment pairs such a line with itself: without it, the
// lines before it add at most their own number and the lines after it at most
// their own alignment, one less than the best. What lies outside it is equal
// and aligns in one way, so dropping it never changes the answer of ambiguous.
// Repeated lines next to the edit stay in the region.
func alignmentRegion(a, b []string) ([]string, []string) {
	inA, inB := lineCounts(a), lineCounts(b)
	once := func(line string) bool { return inA[line] == 1 && inB[line] == 1 }
	start := 0
	for i := 0; i < min(len(a), len(b)) && a[i] == b[i]; i++ {
		if once(a[i]) {
			start = i + 1
		}
	}
	a, b = a[start:], b[start:]
	end := 0
	for i := 1; i <= min(len(a), len(b)) && a[len(a)-i] == b[len(b)-i]; i++ {
		if once(a[len(a)-i]) {
			end = i
		}
	}
	return a[:len(a)-end], b[:len(b)-end]
}

func lineCounts(rows []string) map[string]int {
	counts := make(map[string]int, len(rows))
	for _, line := range rows {
		counts[line]++
	}
	return counts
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
