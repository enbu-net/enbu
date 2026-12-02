package merge

import (
	"fmt"
	"maps"
	"math/rand/v2"
	"reflect"
	"slices"
	"strings"
	"testing"
)

// foldCase is n heads forked from one base of keys keys, each head changing a
// key of its own. With text set, every value is a text file of lines lines
// and each head changes one line of the first file, so every step merges it
// as text.
func foldCase(n, keys, lines int, text bool) (base map[string]string, heads []map[string]string) {
	base = map[string]string{}
	for k := 0; k < keys; k++ {
		if text {
			var b strings.Builder
			for l := 0; l < lines; l++ {
				fmt.Fprintf(&b, "line %d of file %d\n", l, k)
			}
			base[fmt.Sprintf("F%04d", k)] = b.String()
		} else {
			base[fmt.Sprintf("K%04d", k)] = fmt.Sprintf("value-%d", k)
		}
	}
	for h := 0; h < n; h++ {
		head := make(map[string]string, len(base))
		for k, v := range base {
			head[k] = v
		}
		if text {
			lines := strings.SplitAfter(head["F0000"], "\n")
			lines[h*2] = fmt.Sprintf("changed by head %d\n", h)
			head["F0000"] = strings.Join(lines, "")
		} else {
			head[fmt.Sprintf("K%04d", h)] = fmt.Sprintf("head-%d", h)
		}
		heads = append(heads, head)
	}
	return base, heads
}

func textContents(_, base, ours, theirs string) (string, bool) { return Text(base, ours, theirs) }

// BenchmarkFold measures merging n concurrent heads in every order, which
// grows as n! (120 orders of 4 steps for 5 heads), by environment size.
func BenchmarkFold(b *testing.B) {
	for _, tc := range []struct {
		keys, lines int
		text        bool
	}{
		{keys: 10}, {keys: 100}, {keys: 1000}, {keys: 5000},
		// 16 files of about 55 KiB, near the most an environment holds,
		// where the heads changed one of them: the others are copied.
		{keys: 16, lines: 2800, text: true},
	} {
		for n := 2; n <= MaxFoldHeads; n++ {
			name := fmt.Sprintf("heads-%d/keys-%d", n, tc.keys)
			if tc.text {
				name = fmt.Sprintf("heads-%d/one-of-%d-files-%dlines", n, tc.keys, tc.lines)
			}
			base, heads := foldCase(n, tc.keys, tc.lines, tc.text)
			bases := func([]int, int) ([]map[string]string, error) { return []map[string]string{base}, nil }
			b.Run(name, func(b *testing.B) {
				for b.Loop() {
					out, conflicts, err := FoldWith(heads, bases, nil, nil, textContents)
					if err != nil || len(conflicts) != 0 || len(out) != len(base) {
						b.Fatalf("fold: %d keys, %v, %v", len(out), conflicts, err)
					}
				}
			})
		}
	}
}

// FoldWith folds only the keys the heads differ on. It must decide exactly as
// folding every key does, whatever the bases hold for the keys left out.
func TestFoldWithMatchesFoldingEveryKey(t *testing.T) {
	t.Parallel()
	r := rand.New(rand.NewPCG(1, 2))
	values := []string{"a\n", "b\n", "a\nb\n", "a\nc\n", "x\nb\n"}
	draw := func() map[string]string {
		m := map[string]string{}
		for _, k := range []string{"K0", "K1", "K2", "K3"} {
			if r.IntN(4) > 0 {
				m[k] = values[r.IntN(len(values))]
			}
		}
		return m
	}
	for i := 0; i < 2000; i++ {
		n := 2 + r.IntN(MaxFoldHeads-1)
		heads := make([]map[string]string, n)
		for h := range heads {
			heads[h] = draw()
			if h > 0 && r.IntN(2) == 0 {
				heads[h] = maps.Clone(heads[r.IntN(h)])
				heads[h][fmt.Sprintf("K%d", r.IntN(4))] = values[r.IntN(len(values))]
			}
		}
		baseSets := map[string][]map[string]string{}
		bases := func(merged []int, next int) ([]map[string]string, error) {
			key := fmt.Sprint(merged, next)
			if _, ok := baseSets[key]; !ok {
				b := make([]map[string]string, r.IntN(3))
				for j := range b {
					b[j] = draw()
				}
				baseSets[key] = b
			}
			return baseSets[key], nil
		}
		var choices map[string]Choice
		if r.IntN(3) == 0 {
			choices = map[string]Choice{"K1": {Value: "chosen"}, "K2": {Delete: true}}
		}
		want, wantConflicts, err := fold(heads, bases, nil, choices, textContents)
		if err != nil {
			t.Fatal(err)
		}
		got, gotConflicts, err := FoldWith(heads, bases, nil, choices, textContents)
		if err != nil {
			t.Fatal(err)
		}
		if !maps.Equal(got, want) || !reflect.DeepEqual(gotConflicts, wantConflicts) {
			t.Fatalf("case %d: heads %q\ngot %q %v\nwant %q %v", i, heads, got, gotConflicts, want, wantConflicts)
		}
	}
}

// TestFoldMergesNearerHeadsFirst: d deleted a key a added and x carried a's
// value forward, while b added the key apart from both. Merged against a
// first, d and x agree the key is gone, and b's value then stands. Merging b
// with x first, against the older base, reads x's carried value as a change:
// a conflict nobody caused, which only the orders nearer rules out.
func TestFoldMergesNearerHeadsFirst(t *testing.T) {
	t.Parallel()
	type m = map[string]string
	const b = 2 // heads: d, x, b
	heads := []m{{"K0": "v"}, {"K0": "w", "K1": "a"}, {"K0": "v", "K1": "b"}}
	near := func(set []int, next int) bool {
		for _, i := range append(slices.Clone(set), next) {
			if i == b {
				return false
			}
		}
		return true
	}
	bases := func(merged []int, next int) ([]m, error) {
		if near(merged, next) {
			return []m{{"K0": "v", "K1": "a"}}, nil
		}
		return []m{{"K0": "v"}}, nil
	}
	nearer := func(merged []int, x int, other []int, y int) bool {
		return near(merged, x) && !near(other, y)
	}
	got, conflicts, err := FoldWith(heads, bases, nearer, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(conflicts) != 0 || got["K1"] != "b" || got["K0"] != "w" {
		t.Fatalf("got %v, conflicts %v; want K0=w K1=b", got, conflicts)
	}
	_, conflicts, err = FoldWith(heads, bases, nil, nil, nil)
	if err != nil || !slices.ContainsFunc(conflicts, func(c Conflict) bool { return c.Key == "K1" }) {
		t.Fatalf("without nearer, some order should conflict on K1, or the test no longer shows the case: %v, %v", conflicts, err)
	}
}

// TestFoldKeepsARevertOverACarriedValue: r set K to 1, a reverted it to 0
// and b carried r's 1 forward, while c set K to 2 apart from all of them.
// As git merges, a and b merge first against r, to a's revert, and c's change
// then stands against the base. b's 1 is not a change of b's own, so it does
// not conflict with c: whoever wrote the 1 already saw it reverted.
func TestFoldKeepsARevertOverACarriedValue(t *testing.T) {
	t.Parallel()
	type m = map[string]string
	const c = 2 // heads: a, b, c
	heads := []m{{"K": "0", "B": "a"}, {"K": "1", "B": "b"}, {"K": "2", "B": "a"}}
	near := func(set []int, next int) bool {
		return next != c && !slices.Contains(set, c)
	}
	bases := func(merged []int, next int) ([]m, error) {
		if near(merged, next) {
			return []m{{"K": "1", "B": "a"}}, nil
		}
		return []m{{"K": "0", "B": "a"}}, nil
	}
	nearer := func(merged []int, x int, other []int, y int) bool {
		return near(merged, x) && !near(other, y)
	}
	got, conflicts, err := FoldWith(heads, bases, nearer, nil, nil)
	if err != nil || len(conflicts) != 0 || got["K"] != "2" || got["B"] != "b" {
		t.Fatalf("got %v, conflicts %v, %v; want K=2 B=b", got, conflicts, err)
	}
}

// TestOrdersMergeNearerHeadsFirst pins which orders FoldWith counts for a
// hand-built Nearer: heads in groups, where heads of one group share more
// history with each other than with the rest, and group 0 most.
func TestOrdersMergeNearerHeadsFirst(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name  string
		group []int // group of each head; a lower group is nearer
		want  [][]int
	}{
		{"equal nearness counts every order", []int{0, 0, 0}, [][]int{{0, 1, 2}, {0, 2, 1}, {1, 0, 2}, {1, 2, 0}, {2, 0, 1}, {2, 1, 0}}},
		{"the nearest pair comes first", []int{0, 0, 1}, [][]int{{0, 1, 2}, {1, 0, 2}}},
		{"no head starts outside the nearest pair", []int{1, 0, 0}, [][]int{{1, 2, 0}, {2, 1, 0}}},
		{"each next head is the nearest left", []int{0, 2, 0, 1}, [][]int{{0, 2, 3, 1}, {2, 0, 3, 1}}},
		{"two heads have one order each way", []int{0, 1}, [][]int{{0, 1}, {1, 0}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			// The history a set shares with the next head is the history
			// of the farthest group among them.
			shared := func(merged []int, next int) int {
				g := tc.group[next]
				for _, m := range merged {
					g = max(g, tc.group[m])
				}
				return g
			}
			nearer := func(merged []int, x int, other []int, y int) bool {
				return shared(merged, x) < shared(other, y)
			}
			var got [][]int
			orders(len(tc.group), nearer, func(order []int) bool {
				got = append(got, slices.Clone(order))
				return true
			})
			slices.SortFunc(got, slices.Compare)
			if !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("orders = %v, want %v", got, tc.want)
			}
		})
	}
}
