package merge

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

// script holds one person's edits in the coordinates of the base: the lines
// inserted in front of each base line (and at the end), and the lines deleted.
type script struct {
	inserted []string
	deleted  []bool
}

func newScript(n int) script { return script{make([]string, n+1), make([]bool, n)} }

// applyBoth is the oracle. It uses neither a diff nor the production merge.
func applyBoth(base string, x, y script) string {
	var out strings.Builder
	for gap := range len(base) + 1 {
		out.WriteString(x.inserted[gap] + y.inserted[gap])
		if gap < len(base) && !x.deleted[gap] && !y.deleted[gap] {
			out.WriteByte(base[gap])
		}
	}
	return out.String()
}

func (s script) with(edit func(*script)) script {
	c := script{append([]string{}, s.inserted...), append([]bool{}, s.deleted...)}
	edit(&c)
	return c
}

// scripts lists every script of one or two single-line edits.
func scripts(n int, alphabet string) []script {
	var out []script
	seen := map[string]bool{}
	level := []script{newScript(n)}
	for range 2 {
		var next []script
		add := func(s script) {
			if key := fmt.Sprint(s); !seen[key] {
				seen[key] = true
				next = append(next, s)
			}
		}
		for _, s := range level {
			for gap := range n + 1 {
				for _, line := range alphabet {
					add(s.with(func(c *script) { c.inserted[gap] += string(line) }))
				}
			}
			for i := range n {
				if !s.deleted[i] {
					add(s.with(func(c *script) { c.deleted[i] = true }))
				}
			}
		}
		out = append(out, next...)
		level = next
	}
	return out
}

// touched numbers the gaps and lines of the base in order.
func (s script) touched() uint {
	var bits uint
	for gap, text := range s.inserted {
		if text != "" {
			bits |= 1 << (2 * gap)
		}
	}
	for i, gone := range s.deleted {
		if gone {
			bits |= 1 << (2*i + 1)
		}
	}
	return bits
}

func column(s string) string {
	var out strings.Builder
	for i := range len(s) {
		out.WriteString(s[i:i+1] + "\n")
	}
	return out.String()
}

// Every pair of edits that neither overlap nor touch has one right result.
// SafeText must return that result or nothing, whatever lines repeat.
func TestSafeTextSeparateScripts(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		alphabet       string
		size           int
		pairs, offered int
	}{
		{"AB", 1, 66, 8}, {"AB", 2, 836, 52}, {"AB", 3, 6192, 238}, {"AB", 4, 34780, 930}, {"AB", 5, 162740, 3302},
		{"ABC", 3, 85752, 10440}, {"ABC", 4, 707793, 69030},
	} {
		if testing.Short() && test.pairs > 100_000 {
			continue
		}
		pairs, offered := 0, 0
		for _, base := range words(test.alphabet, test.size) {
			p, o := separateScripts(t, base, test.alphabet)
			pairs, offered = pairs+p, offered+o
		}
		t.Logf("lines=%s size=%d pairs=%d offered=%d", test.alphabet, test.size, pairs, offered)
		if pairs != test.pairs || offered < test.offered {
			t.Errorf("lost coverage: pairs=%d offered=%d", pairs, offered)
		}
	}
}

func words(alphabet string, size int) []string {
	out := []string{""}
	for range size {
		var next []string
		for _, w := range out {
			for _, c := range alphabet {
				next = append(next, w+string(c))
			}
		}
		out = next
	}
	return out
}

func separateScripts(t *testing.T, base, alphabet string) (int, int) {
	t.Helper()
	all := scripts(len(base), alphabet)
	text := make([]string, len(all))
	masks := make([]uint, len(all))
	for i, s := range all {
		text[i] = column(applyBoth(base, s, newScript(len(base))))
		masks[i] = s.touched()
	}
	old := column(base)
	pairs, offered := 0, 0
	for i, x := range all {
		near := masks[i] | masks[i]<<1 | masks[i]>>1
		for j := range i {
			if near&masks[j] != 0 || text[i] == text[j] || text[i] == old || text[j] == old {
				continue
			}
			pairs++
			got, ok := SafeText(old, text[i], text[j])
			if !ok {
				continue
			}
			offered++
			if want := column(applyBoth(base, x, all[j])); got != want {
				t.Fatalf("base=%q left=%q right=%q got %q want %q", old, text[i], text[j], got, want)
			}
		}
	}
	return pairs, offered
}

// Dropping shared ends up to a unique line must not change the answer.
func TestAlignmentRegionKeepsAmbiguity(t *testing.T) {
	t.Parallel()
	var all []string
	for n := range 6 {
		all = append(all, words("ABC", n)...)
	}
	reduced := 0
	for _, x := range all {
		for _, y := range all {
			a, b := lines(column(x)), lines(column(y))
			left, right := alignmentRegion(a, b)
			if len(left) < len(a) {
				reduced++
			}
			if ambiguous(a, b) != ambiguous(left, right) {
				t.Fatalf("%q and %q: whole=%v region=%v", x, y, ambiguous(a, b), ambiguous(left, right))
			}
		}
	}
	if reduced == 0 {
		t.Fatal("no shared end was dropped")
	}
}

func TestSafeTextInsertionBesideSharedLine(t *testing.T) {
	t.Parallel()
	for _, test := range [][3]string{
		{"AB", "AAB", "AABA"},
		{"売100合", "売100100合", "売100100合備"},
	} {
		var in [3]string
		for i, s := range test {
			in[i] = strings.Join(strings.Split(strings.ReplaceAll(s, "100", "百"), ""), "\n") + "\n"
		}
		if out, ok := SafeText(in[0], in[1], in[2]); ok {
			t.Errorf("offered %q", out)
		}
	}
}

func TestSafeTextLargeFiles(t *testing.T) {
	t.Parallel()
	numbered := func(n int) []string {
		rows := make([]string, n)
		for i := range rows {
			rows[i] = fmt.Sprintf("row %d\n", i)
		}
		return rows
	}
	change := func(rows []string, i int, s string) string {
		c := append([]string{}, rows...)
		c[i] = s
		return strings.Join(c, "")
	}
	plain := numbered(100_000)
	// Blank lines and braces repeat in ordinary sources. Unique lines nearby
	// keep the searched region small.
	mixed := numbered(100_000)
	for i := range mixed {
		if i%3 == 0 {
			mixed[i] = "\n"
		}
	}
	same := make([]string, 5_000)
	for i := range same {
		same[i] = "0\n"
	}
	middle := numbered(2_000)
	for _, test := range []struct {
		name string
		rows []string
		i, j int
		ok   bool
	}{
		{"unique", plain, 50_000, 50_002, true},
		{"mixed", mixed, 50_000, 50_002, true},
		{"limit", middle, 1, 1_998, true},
		{"beyond Text's limit", plain, 10, 90_000, false},
		{"all equal", same, 2_500, 2_502, false},
	} {
		start := time.Now()
		_, ok := SafeText(strings.Join(test.rows, ""), change(test.rows, test.i, "left\n"), change(test.rows, test.j, "right\n"))
		t.Logf("%s: offered=%v in %v", test.name, ok, time.Since(start))
		if ok != test.ok {
			t.Errorf("%s: offered=%v", test.name, ok)
		}
	}
}
