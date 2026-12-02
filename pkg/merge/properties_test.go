package merge

import (
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"

	"pgregory.net/rapid"
)

// Small key and value sets, so heads collide often.
var (
	genKeys   = rapid.SampledFrom([]string{"A", "B", "C", "D"})
	genValues = rapid.SampledFrom([]string{"1", "2", "3"})
)

func genMap(t *rapid.T, label string) map[string]string {
	return rapid.MapOf(genKeys, genValues).Draw(t, label)
}

// genHeads draws heads that each change the base a little, as concurrent
// writers do.
func genHeads(t *rapid.T, base map[string]string) []map[string]string {
	n := rapid.IntRange(1, 4).Draw(t, "heads")
	heads := make([]map[string]string, n)
	for i := range heads {
		h := maps.Clone(base)
		for _, k := range rapid.SliceOfDistinct(genKeys, rapid.ID).Draw(t, "changed keys") {
			if rapid.Bool().Draw(t, "delete") {
				delete(h, k)
			} else {
				h[k] = genValues.Draw(t, "value")
			}
		}
		heads[i] = h
	}
	return heads
}

func same(a, b map[string]string, ac, bc []Conflict) bool {
	return maps.Equal(a, b) && fmt.Sprint(ac) == fmt.Sprint(bc)
}

func TestMergeProperties(t *testing.T) {
	t.Parallel()
	rapid.Check(t, func(t *rapid.T) {
		base := genMap(t, "base")
		heads := genHeads(t, base)
		out, conflicts := Merge([]map[string]string{base}, heads, nil)

		// The order of the heads does not matter.
		perm := rapid.Permutation(heads).Draw(t, "order")
		if pout, pconflicts := Merge([]map[string]string{base}, perm, nil); !same(out, pout, conflicts, pconflicts) {
			t.Fatalf("order changed the merge: %v %v vs %v %v", out, conflicts, pout, pconflicts)
		}
		conflicted := map[string]bool{}
		for _, c := range conflicts {
			conflicted[c.Key] = true
			// Nothing is chosen silently: a conflicted key stays out, and
			// every head's value is a candidate.
			if _, ok := out[c.Key]; ok {
				t.Fatalf("conflicted key %s has a value", c.Key)
			}
			for _, h := range heads {
				if !slices.Contains(c.Candidates, side{h}.get(c.Key)) {
					t.Fatalf("%s: %v misses a head's value", c.Key, c.Candidates)
				}
			}
		}
		for k, v := range out {
			// Every value comes from a head; none is invented.
			if !slices.ContainsFunc(heads, func(h map[string]string) bool { return h[k] == v }) {
				t.Fatalf("%s=%s is in no head", k, v)
			}
		}
		// A key every head left as it was in the base keeps it, and a key one
		// head alone changed takes that change.
		for _, k := range []string{"A", "B", "C", "D"} {
			var changed []Value
			for _, h := range heads {
				if v := (side{h}).get(k); v != (side{base}).get(k) && !slices.Contains(changed, v) {
					changed = append(changed, v)
				}
			}
			want := (side{base}).get(k)
			if len(changed) == 1 {
				want = changed[0]
			}
			if len(changed) > 1 != conflicted[k] {
				t.Fatalf("%s: changes %v, conflicted %v", k, changed, conflicted[k])
			}
			if got := (side{out}).get(k); len(changed) <= 1 && got != want {
				t.Fatalf("%s = %v, want %v", k, got, want)
			}
		}
		// A choice settles exactly the conflicts it names.
		choices := map[string]Choice{}
		for _, c := range conflicts {
			choices[c.Key] = Choice{Value: "chosen"}
		}
		choices["unconflicted"] = Choice{Value: "ignored"}
		settled, rest := Merge([]map[string]string{base}, heads, choices)
		if len(rest) != 0 {
			t.Fatalf("choices left conflicts %v", rest)
		}
		for k, v := range settled {
			if conflicted[k] && v != "chosen" || !conflicted[k] && out[k] != v {
				t.Fatalf("%s = %s after choosing", k, v)
			}
		}
	})
}

func TestMergeOfOneHeadIsThatHead(t *testing.T) {
	t.Parallel()
	rapid.Check(t, func(t *rapid.T) {
		base, head := genMap(t, "base"), genMap(t, "head")
		for _, heads := range [][]map[string]string{{head}, {head, head}, {base, head}} {
			if out, conflicts := Merge([]map[string]string{base}, heads, nil); !maps.Equal(out, head) || len(conflicts) > 0 {
				t.Fatalf("Merge(%v, %v) = %v %v", base, heads, out, conflicts)
			}
		}
	})
}

func TestFoldOrderDoesNotMatter(t *testing.T) {
	t.Parallel()
	rapid.Check(t, func(t *rapid.T) {
		base := genMap(t, "base")
		heads := genHeads(t, base)
		bases := func([]int, int) ([]map[string]string, error) { return []map[string]string{base}, nil }
		out, conflicts, err := Fold(heads, bases, nil)
		if err != nil {
			t.Fatal(err)
		}
		pout, pconflicts, err := Fold(rapid.Permutation(heads).Draw(t, "order"), bases, nil)
		if err != nil {
			t.Fatal(err)
		}
		if !same(out, pout, conflicts, pconflicts) {
			t.Fatalf("order changed the fold: %v %v vs %v %v", out, conflicts, pout, pconflicts)
		}
		// Against one common base, folding agrees with merging all at once.
		mout, mconflicts := Merge([]map[string]string{base}, heads, nil)
		if !same(out, mout, conflicts, mconflicts) {
			t.Fatalf("fold %v %v, merge %v %v", out, conflicts, mout, mconflicts)
		}
	})
}

func genText(t *rapid.T, label string) string {
	lines := rapid.SliceOfN(rapid.SampledFrom([]string{"a\n", "b\n", "c\n", "d\n", "e"}), 0, 6).Draw(t, label)
	return strings.Join(lines, "")
}

func TestTextProperties(t *testing.T) {
	t.Parallel()
	rapid.Check(t, func(t *rapid.T) {
		base, ours, theirs := genText(t, "base"), genText(t, "ours"), genText(t, "theirs")
		// A side that changed nothing takes the other side.
		for _, tc := range [][3]string{{base, base, ours}, {base, ours, base}, {base, ours, ours}} {
			if got, ok := Text(tc[0], tc[1], tc[2]); !ok || got != ours {
				t.Fatalf("Text(%q, %q, %q) = %q, %v; want %q", tc[0], tc[1], tc[2], got, ok, ours)
			}
		}
		// Which side is ours does not matter.
		a, aok := Text(base, ours, theirs)
		b, bok := Text(base, theirs, ours)
		if aok != bok || aok && a != b {
			t.Fatalf("Text is not symmetric: %q %v vs %q %v", a, aok, b, bok)
		}
		// A merge never invents lines: each comes from one of the three.
		if aok {
			for _, l := range lines(a) {
				if !slices.Contains(lines(base), l) && !slices.Contains(lines(ours), l) && !slices.Contains(lines(theirs), l) {
					t.Fatalf("merged line %q is in none of the three", l)
				}
			}
		}
	})
}

func TestTextNeverMergesBinary(t *testing.T) {
	t.Parallel()
	rapid.Check(t, func(t *rapid.T) {
		text := genText(t, "text")
		binary := text + "\xff"
		for _, args := range [][3]string{{binary, text, text}, {text, binary, text}, {text, text, binary}} {
			if _, ok := Text(args[0], args[1], args[2]); ok {
				t.Fatalf("merged non-UTF-8 %q", args)
			}
		}
	})
}
