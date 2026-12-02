package protocol

import (
	"fmt"
	"slices"
	"testing"

	"pgregory.net/rapid"
)

// graph draws a revision DAG whose revision i has parents among 0..i-1, some
// of them missing from storage, with every revision no other names a head.
type graph struct {
	parents   map[string][]string
	ancestors map[string]map[string]bool
	heads     []string
	trusted   map[string]bool
}

func drawGraph(t *rapid.T) graph {
	n := rapid.IntRange(1, 10).Draw(t, "revisions")
	g := graph{parents: map[string][]string{}, ancestors: map[string]map[string]bool{}, trusted: map[string]bool{}}
	named := map[string]bool{}
	for i := range n {
		rev := fmt.Sprintf("r%02d", i)
		g.ancestors[rev] = map[string]bool{}
		for j := range i {
			if !rapid.Bool().Draw(t, fmt.Sprintf("%d names %d", i, j)) {
				continue
			}
			parent := fmt.Sprintf("r%02d", j)
			named[parent] = true
			g.ancestors[rev][parent] = true
			for a := range g.ancestors[parent] {
				g.ancestors[rev][a] = true
			}
			if rapid.Bool().Draw(t, fmt.Sprintf("%d present", j)) {
				g.parents[rev] = append(g.parents[rev], parent)
			}
		}
		g.trusted[rev] = rapid.Bool().Draw(t, fmt.Sprintf("%d trusted", i))
	}
	for rev := range g.ancestors {
		if !named[rev] {
			g.heads = append(g.heads, rev)
		}
	}
	slices.Sort(g.heads)
	return g
}

func (g graph) revisions() Revisions {
	return Revisions{
		Heads:   g.heads,
		Parents: func(rev string) []string { return g.parents[rev] },
		Covers:  func(rev, ancestor string) bool { return g.ancestors[rev][ancestor] },
	}
}

// standIns are the revisions reached from the heads through set-aside ones.
func (g graph) standIns() map[string]bool {
	reached := map[string]bool{}
	var visit func(string)
	visit = func(rev string) {
		if reached[rev] {
			return
		}
		reached[rev] = true
		if !g.trusted[rev] {
			for _, p := range g.parents[rev] {
				visit(p)
			}
		}
	}
	for _, h := range g.heads {
		visit(h)
	}
	return reached
}

func TestTrustedHeadsProperties(t *testing.T) {
	t.Parallel()
	rapid.Check(t, func(t *rapid.T) {
		g := drawGraph(t)
		out := TrustedHeads(g.revisions(), func(rev string) bool { return g.trusted[rev] })
		if !slices.IsSorted(out) || len(slices.Compact(slices.Clone(out))) != len(out) {
			t.Fatalf("not sorted and unique: %v", out)
		}
		reached := g.standIns()
		for _, rev := range out {
			if !g.trusted[rev] {
				t.Fatalf("%s is not trusted", rev)
			}
			if !reached[rev] {
				t.Fatalf("%s stands in for no head", rev)
			}
			for _, other := range out {
				if g.ancestors[other][rev] {
					t.Fatalf("%s covers %s", other, rev)
				}
			}
		}
		// Every trusted revision reached is picked or covered by one picked.
		for rev := range reached {
			if g.trusted[rev] && !slices.Contains(out, rev) &&
				!slices.ContainsFunc(out, func(o string) bool { return g.ancestors[o][rev] }) {
				t.Fatalf("%s is lost: %v", rev, out)
			}
		}
	})
}

func TestTrustedHeadsSetsAsideAnUntrustedHead(t *testing.T) {
	t.Parallel()
	// b is untrusted on a; c is trusted on a. a stands in for b but c covers it.
	parents := map[string][]string{"b": {"a"}, "c": {"a"}}
	g := Revisions{
		Heads:   []string{"b", "c"},
		Parents: func(rev string) []string { return parents[rev] },
		Covers:  func(rev, ancestor string) bool { return ancestor == "a" && rev != "a" },
	}
	if got := TrustedHeads(g, func(rev string) bool { return rev != "b" }); !slices.Equal(got, []string{"c"}) {
		t.Fatalf("TrustedHeads = %v, want [c]", got)
	}
	if got := TrustedHeads(g, func(string) bool { return false }); len(got) != 0 {
		t.Fatalf("TrustedHeads with nothing trusted = %v", got)
	}
}
