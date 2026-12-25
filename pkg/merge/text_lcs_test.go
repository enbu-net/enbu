package merge

import (
	"fmt"
	"slices"
	"strings"
	"testing"
)

func distantEdits(lineWidth int) (base, ours, theirs, want string) {
	shared := strings.Repeat("x", lineWidth)
	var middle strings.Builder
	for i := range maxTextLines - 2 {
		_, _ = fmt.Fprintf(&middle, "%s%04d\n", shared, i+1)
	}
	body := middle.String()
	first := shared + "0000\n"
	last := fmt.Sprintf("%s%04d\n", shared, maxTextLines-1)
	return first + body + last, "ours\n" + body + last, first + body + "theirs\n", "ours\n" + body + "theirs\n"
}

func TestTextDistantEditsLargeMiddle(t *testing.T) {
	t.Parallel()
	for _, width := range []int{0, 360} {
		base, ours, theirs, want := distantEdits(width)
		got, ok := Text(base, ours, theirs)
		if !ok || got != want {
			t.Fatalf("distant edits failed at width %d", width)
		}
	}
}

func BenchmarkTextDistantEdits(b *testing.B) {
	for _, width := range []int{0, 360} {
		b.Run(fmt.Sprint(width), func(b *testing.B) {
			base, ours, theirs, want := distantEdits(width)
			b.SetBytes(int64(len(base)))
			b.ReportAllocs()
			b.ResetTimer()
			for range b.N {
				got, ok := Text(base, ours, theirs)
				if !ok || got != want {
					b.Fatal("not merged")
				}
			}
		})
	}
}

// The former full-table recurrence is an independent, straightforward
// reference for the compact traceback. Check all ties, not just LCS length.
func TestMatchTracebackExhaustive(t *testing.T) {
	t.Parallel()
	cases, layer := [][]string{nil}, [][]string{nil}
	for range 5 {
		var next [][]string
		for _, prefix := range layer {
			for _, line := range []string{"a", "b", "c"} {
				next = append(next, append(slices.Clone(prefix), line))
			}
		}
		cases = append(cases, next...)
		layer = next
	}
	for _, a := range cases {
		for _, b := range cases {
			got, want := match(a, b), referenceMatch(a, b)
			if !slices.Equal(got, want) {
				t.Fatalf("traceback for %v / %v = %v, want %v", a, b, got, want)
			}
		}
	}
}

func TestLcsTraceStorage(t *testing.T) {
	t.Parallel()
	lines := make([]int, maxTextLines)
	if got := len(lcsTrace(lines, lines)); got != (maxTextLines*maxTextLines+7)/8 {
		t.Fatalf("trace bytes = %d", got)
	}
}

func referenceMatch(a, b []string) []int {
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

// Every permutation/subsequence over four unique IDs is checked against the
// original deterministic recurrence, as well as longer randomized fixtures.
func TestUniqueMatchTraceback(t *testing.T) {
	t.Parallel()
	var cases [][]string
	var visit func([]string, []string)
	visit = func(prefix, remaining []string) {
		cases = append(cases, slices.Clone(prefix))
		for i, line := range remaining {
			visit(append(slices.Clone(prefix), line), append(slices.Clone(remaining[:i]), remaining[i+1:]...))
		}
	}
	visit(nil, []string{"a", "b", "c", "d"})
	compare := func(a, b []string) {
		t.Helper()
		left, right := lineIDs(a, b)
		got, ok := uniqueMatch(left, right)
		want := referenceMatch(a, b)
		if !ok || !slices.Equal(got, want) {
			t.Fatalf("unique traceback for %v / %v = %v, want %v", a, b, got, want)
		}
	}
	for _, a := range cases {
		for _, b := range cases {
			compare(a, b)
		}
	}
	for _, pair := range [][2][]string{{{"a", "a"}, {"a"}}, {{"a"}, {"a", "a"}}} {
		left, right := lineIDs(pair[0], pair[1])
		if _, ok := uniqueMatch(left, right); ok {
			t.Fatal("repeated lines must use the original traceback")
		}
	}
	// Long unique permutations exercise match's threshold and Fenwick tree.
	for seed := range 100 {
		a, b := make([]string, 128), make([]string, 128)
		for i := range a {
			a[i] = fmt.Sprint(i)
			b[i] = fmt.Sprint((i*73+seed)%128 + seed%3)
		}
		compare(a, b)
		if got, want := match(a, b), referenceMatch(a, b); !slices.Equal(got, want) {
			t.Fatal("fast-path traceback differs")
		}
	}
}
