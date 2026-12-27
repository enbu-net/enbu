package merge

import (
	"strings"
	"unicode/utf8"
)

// maxTextLines bounds the lines Text compares, after the lines all three
// share at the start and end: past it the file is a conflict for a person.
const maxTextLines = 2000

// Text merges two changes of a text against their base line by line, the way
// Git merges a file: a part only one side changed takes that side, a part both
// changed the same way takes it, and a part both changed differently is a
// conflict (ok is false). Inside a part both changed, lines are compared one by
// one when no side added or removed lines there, so two people changing
// neighboring lines, such as two variables of a .env, do not conflict. Any of
// the three that is not UTF-8 is a conflict: Text never merges binary data.
func Text(base, ours, theirs string) (merged string, ok bool) {
	if !utf8.ValidString(base) || !utf8.ValidString(ours) || !utf8.ValidString(theirs) {
		return "", false
	}
	// Find the shared ends without first allocating a slice for every line.
	pre := commonLinePrefix(base, ours, theirs)
	endB, endO, endT := commonLineSuffix(base, ours, theirs, pre)
	mb, mo, mt := base[pre:endB], ours[pre:endO], theirs[pre:endT]
	if tooManyLines(mb) || tooManyLines(mo) || tooManyLines(mt) {
		return "", false
	}
	middle, ok := mergeLines(lines(mb), lines(mo), lines(mt))
	if !ok {
		return "", false
	}
	var out strings.Builder
	out.WriteString(base[:pre])
	for _, l := range middle {
		out.WriteString(l)
	}
	out.WriteString(base[endB:])
	return out.String(), true
}

// commonLinePrefix returns the byte length of the complete lines shared at
// the start of all three strings.
func commonLinePrefix(base, ours, theirs string) int {
	end := 0
	for end < len(base) && end < len(ours) && end < len(theirs) {
		endB := nextLineEnd(base, end)
		endO := nextLineEnd(ours, end)
		endT := nextLineEnd(theirs, end)
		if base[end:endB] != ours[end:endO] || base[end:endB] != theirs[end:endT] {
			break
		}
		end = endB
	}
	return end
}

func nextLineEnd(s string, start int) int {
	if i := strings.IndexByte(s[start:], '\n'); i >= 0 {
		return start + i + 1
	}
	return len(s)
}

// commonLineSuffix returns the starts of the complete lines shared at the end
// without crossing the common prefix.
func commonLineSuffix(base, ours, theirs string, prefix int) (int, int, int) {
	endB, endO, endT := len(base), len(ours), len(theirs)
	for endB > prefix && endO > prefix && endT > prefix {
		startB := lastLineStart(base, prefix, endB)
		startO := lastLineStart(ours, prefix, endO)
		startT := lastLineStart(theirs, prefix, endT)
		if base[startB:endB] != ours[startO:endO] || base[startB:endB] != theirs[startT:endT] {
			break
		}
		endB, endO, endT = startB, startO, startT
	}
	return endB, endO, endT
}

func lastLineStart(s string, lower, end int) int {
	if i := strings.LastIndexByte(s[lower:end-1], '\n'); i >= 0 {
		return lower + i + 1
	}
	return lower
}

// tooManyLines counts only up to the limit, before lines allocates its slice.
func tooManyLines(s string) bool {
	for range maxTextLines {
		if s == "" {
			return false
		}
		i := strings.IndexByte(s, '\n')
		if i < 0 {
			return false
		}
		s = s[i+1:]
	}
	return s != ""
}

// lines splits s after each newline, so joining them gives s back.
func lines(s string) []string {
	out := strings.SplitAfter(s, "\n")
	if out[len(out)-1] == "" {
		out = out[:len(out)-1]
	}
	return out
}

// mergeLines is the diff3 walk: it aligns each side with the base, cuts the
// three at the base lines both sides kept, and merges the parts in between.
func mergeLines(base, ours, theirs []string) ([]string, bool) {
	mo, mt := match(base, ours), match(base, theirs)
	var out []string
	i, jo, jt := 0, 0, 0
	for {
		k := i
		for k < len(base) && (mo[k] < 0 || mt[k] < 0) {
			k++
		}
		eo, et := len(ours), len(theirs)
		if k < len(base) {
			eo, et = mo[k], mt[k]
		}
		part, ok := mergePart(base[i:k], ours[jo:eo], theirs[jt:et])
		if !ok {
			return nil, false
		}
		out = append(out, part...)
		if k == len(base) {
			return out, true
		}
		out = append(out, base[k])
		i, jo, jt = k+1, eo+1, et+1
	}
}

// mergePart merges the parts of the three between two kept base lines.
func mergePart(base, ours, theirs []string) ([]string, bool) {
	switch {
	case equalLines(ours, base):
		return theirs, true
	case equalLines(theirs, base), equalLines(ours, theirs):
		return ours, true
	case len(base) == len(ours) && len(base) == len(theirs):
		// Every line was changed in place: merge them one by one.
		out := make([]string, len(base))
		for n := range base {
			switch {
			case ours[n] == base[n]:
				out[n] = theirs[n]
			case theirs[n] == base[n], ours[n] == theirs[n]:
				out[n] = ours[n]
			default:
				return nil, false
			}
		}
		return out, true
	}
	return nil, false
}

func equalLines(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// match returns, for each line of a, the index of the line of b it is paired
// with in a longest common subsequence, or -1.
func match(a, b []string) []int {
	left, right := lineIDs(a, b)
	// For large, unique-line inputs, LCS is the increasing subsequence
	// of matching positions. Keep the existing DP for repeated lines.
	if len(left)*len(right) >= 4096 {
		if out, ok := uniqueMatch(left, right); ok {
			return out
		}
	}
	trace := lcsTrace(left, right)
	n, m := len(a), len(b)
	out := make([]int, n)
	for i := range out {
		out[i] = -1
	}
	for i, j := 0, 0; i < n && j < m; {
		cell := i*m + j
		switch {
		case left[i] == right[j]:
			out[i] = j
			i++
			j++
		case trace[cell/8]&(1<<(cell%8)) == 0:
			i++
		default:
			j++
		}
	}
	return out
}

// lineIDs interns lines by exact equality once rather than comparing every
// pair of potentially long strings in the dynamic program.
func lineIDs(a, b []string) ([]int, []int) {
	ids := make(map[string]int, len(a)+len(b))
	intern := func(lines []string) []int {
		out := make([]int, len(lines))
		for i, line := range lines {
			id, ok := ids[line]
			if !ok {
				id = len(ids)
				ids[line] = id
			}
			out[i] = id
		}
		return out
	}
	return intern(a), intern(b)
}

// lcsTrace needs only the next row and current row of LCS lengths. When
// the lines differ, one bit records which side to skip; equal lines always
// move diagonally. A clear bit retains the skip-A preference on ties.
// Text bounds both dimensions to maxTextLines.
func lcsTrace(left, right []int) []byte {
	n, m := len(left), len(right)
	trace := make([]byte, (n*m+7)/8)
	next, row := make([]int, m+1), make([]int, m+1)
	for i := n - 1; i >= 0; i-- {
		for j := m - 1; j >= 0; j-- {
			switch {
			case left[i] == right[j]:
				row[j] = next[j+1] + 1
			case next[j] >= row[j+1]:
				row[j] = next[j]
			default:
				row[j] = row[j+1]
				cell := i*m + j
				trace[cell/8] |= 1 << (cell % 8)
			}
		}
		next, row = row, next
	}
	return trace
}
