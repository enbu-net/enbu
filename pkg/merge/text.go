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
// neighbouring lines, such as two variables of a .env, do not conflict. Any of
// the three that is not UTF-8 is a conflict: Text never merges binary data.
func Text(base, ours, theirs string) (merged string, ok bool) {
	if !utf8.ValidString(base) || !utf8.ValidString(ours) || !utf8.ValidString(theirs) {
		return "", false
	}
	b, o, t := lines(base), lines(ours), lines(theirs)
	// Lines all three share at both ends need no comparison.
	pre := 0
	for pre < len(b) && pre < len(o) && pre < len(t) && b[pre] == o[pre] && b[pre] == t[pre] {
		pre++
	}
	suf := 0
	for suf < len(b)-pre && suf < len(o)-pre && suf < len(t)-pre &&
		b[len(b)-1-suf] == o[len(o)-1-suf] && b[len(b)-1-suf] == t[len(t)-1-suf] {
		suf++
	}
	mb, mo, mt := b[pre:len(b)-suf], o[pre:len(o)-suf], t[pre:len(t)-suf]
	if len(mb) > maxTextLines || len(mo) > maxTextLines || len(mt) > maxTextLines {
		return "", false
	}
	middle, ok := mergeLines(mb, mo, mt)
	if !ok {
		return "", false
	}
	var out strings.Builder
	for _, l := range b[:pre] {
		out.WriteString(l)
	}
	for _, l := range middle {
		out.WriteString(l)
	}
	for _, l := range b[len(b)-suf:] {
		out.WriteString(l)
	}
	return out.String(), true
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
	n, m := len(a), len(b)
	// lcs[i][j] is the length of the LCS of a[i:] and b[j:].
	lcs := make([][]int32, n+1)
	for i := range lcs {
		lcs[i] = make([]int32, m+1)
	}
	for i := n - 1; i >= 0; i-- {
		for j := m - 1; j >= 0; j-- {
			if a[i] == b[j] {
				lcs[i][j] = lcs[i+1][j+1] + 1
			} else {
				lcs[i][j] = max(lcs[i+1][j], lcs[i][j+1])
			}
		}
	}
	out := make([]int, n)
	for i := range out {
		out[i] = -1
	}
	for i, j := 0, 0; i < n && j < m; {
		switch {
		case a[i] == b[j]:
			out[i] = j
			i++
			j++
		case lcs[i+1][j] >= lcs[i][j+1]:
			i++
		default:
			j++
		}
	}
	return out
}
