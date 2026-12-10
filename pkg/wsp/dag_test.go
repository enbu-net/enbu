package wsp

import (
	"fmt"
	"math/rand/v2"
	"reflect"
	"testing"

	"github.com/opencontainers/go-digest"
)

func d(s string) digest.Digest { return digest.SHA384.FromString(s) }

func sorted(ds ...digest.Digest) []digest.Digest { sortDigests(ds); return ds }

func TestGraphHeadsAndMergeBase(t *testing.T) {
	t.Parallel()
	g := NewGraph()
	a, b, c := d("a"), d("b"), d("c")
	g.Add(a, nil)
	g.Add(b, []digest.Digest{a})
	g.Add(c, []digest.Digest{a})
	if got := g.Heads(); !reflect.DeepEqual(got, sorted(b, c)) {
		t.Fatalf("heads = %v", got)
	}
	if got := g.MergeBases([]digest.Digest{b, c}); !reflect.DeepEqual(got, []digest.Digest{a}) {
		t.Fatalf("merge base = %v", got)
	}
	m := d("m")
	g.Add(m, sorted(b, c))
	if got := g.Heads(); !reflect.DeepEqual(got, []digest.Digest{m}) {
		t.Fatalf("heads after merge = %v", got)
	}
}

func TestGraphCrissCrossHasTwoMergeBases(t *testing.T) {
	t.Parallel()
	// Each branch merged the other's tip: x and y both have b and c as parents.
	g := NewGraph()
	a, b, c := d("a"), d("b"), d("c")
	x, y := d("x"), d("y")
	g.Add(a, nil)
	g.Add(b, []digest.Digest{a})
	g.Add(c, []digest.Digest{a})
	g.Add(x, sorted(b, c))
	g.Add(y, sorted(b, c))
	if got := g.MergeBases([]digest.Digest{x, y}); !reflect.DeepEqual(got, sorted(b, c)) {
		t.Fatalf("criss-cross bases = %v", got)
	}
}

func TestGraphUnrelatedRootsAndMissingParents(t *testing.T) {
	t.Parallel()
	g := NewGraph()
	a, b, ghost := d("a"), d("b"), d("ghost")
	g.Add(a, nil)
	g.Add(b, []digest.Digest{ghost})
	if got := g.MergeBases([]digest.Digest{a, b}); len(got) != 0 {
		t.Fatalf("unrelated roots share %v", got)
	}
	if got := g.Missing(); !reflect.DeepEqual(got, []digest.Digest{ghost}) {
		t.Fatalf("missing = %v", got)
	}
	if got := g.Heads(); !reflect.DeepEqual(got, sorted(a, b)) {
		t.Fatalf("heads = %v", got)
	}
}

// MergeBasesBetween finds the bases of a head against everything already
// merged: the shared parent of two heads, not the root all three share.
func TestGraphMergeBasesBetweenMergedHeadsAndAnother(t *testing.T) {
	t.Parallel()
	g := NewGraph()
	root, x, left, middle, right := d("root"), d("x"), d("left"), d("middle"), d("right")
	g.Add(root, nil)
	g.Add(x, []digest.Digest{root})
	g.Add(left, []digest.Digest{x})
	g.Add(middle, []digest.Digest{x})
	g.Add(right, []digest.Digest{root})
	if got := g.MergeBasesBetween([]digest.Digest{left}, middle); !reflect.DeepEqual(got, []digest.Digest{x}) {
		t.Fatalf("bases of middle against left = %v", got)
	}
	if got := g.MergeBasesBetween([]digest.Digest{left, middle}, right); !reflect.DeepEqual(got, []digest.Digest{root}) {
		t.Fatalf("bases of right against left and middle = %v", got)
	}
}

// naiveMergeBases is the definition MergeBases implements: common ancestors of
// every head that are no strict ancestor of another common ancestor.
func naiveMergeBases(g *Graph, heads []digest.Digest) []digest.Digest {
	common := g.Ancestors(heads[0])
	for _, h := range heads[1:] {
		anc := g.Ancestors(h)
		for x := range common {
			if !anc[x] {
				delete(common, x)
			}
		}
	}
	var out []digest.Digest
	for x := range common {
		lowest := true
		for y := range common {
			if y != x && g.Ancestors(y)[x] {
				lowest = false
				break
			}
		}
		if lowest {
			out = append(out, x)
		}
	}
	sortDigests(out)
	return out
}

func TestGraphMergeBasesMatchesDefinitionOnRandomDAGs(t *testing.T) {
	t.Parallel()
	rng := rand.New(rand.NewPCG(1, 2))
	for round := range 300 {
		g := NewGraph()
		var nodes []digest.Digest
		n := 2 + rng.IntN(30)
		for i := range n {
			x := d(fmt.Sprintf("%d-%d", round, i))
			var ps []digest.Digest
			for range rng.IntN(3) {
				if len(nodes) > 0 {
					ps = append(ps, nodes[rng.IntN(len(nodes))])
				}
			}
			if rng.IntN(8) == 0 {
				ps = append(ps, d(fmt.Sprintf("missing-%d-%d", round, i)))
			}
			g.Add(x, ps)
			nodes = append(nodes, x)
		}
		heads := []digest.Digest{nodes[rng.IntN(n)], nodes[rng.IntN(n)]}
		if rng.IntN(2) == 0 {
			heads = append(heads, nodes[rng.IntN(n)])
		}
		want := naiveMergeBases(g, heads)
		if got := g.MergeBases(heads); !reflect.DeepEqual(got, want) {
			t.Fatalf("round %d: MergeBases(%v) = %v, want %v", round, heads, got, want)
		}
		if got, want := g.MergeBasesBetween(heads[:1], heads[1]), naiveMergeBases(g, heads[:2]); !reflect.DeepEqual(got, want) {
			t.Fatalf("round %d: MergeBasesBetween = %v, want %v", round, got, want)
		}
	}
}

// linearFork is n revisions in a line and two heads on top of the last one.
func linearFork(n int) (*Graph, []digest.Digest) {
	g := NewGraph()
	var prev []digest.Digest
	for i := range n {
		x := d(fmt.Sprintf("r%d", i))
		g.Add(x, prev)
		prev = []digest.Digest{x}
	}
	l, r := d("left"), d("right")
	g.Add(l, prev)
	g.Add(r, prev)
	return g, []digest.Digest{l, r}
}

func TestGraphMergeBasesOfLongHistory(t *testing.T) {
	t.Parallel()
	// 20,000 revisions is the read limit; the merge base must stay linear in it.
	g, heads := linearFork(20_000)
	if got, want := g.MergeBases(heads), []digest.Digest{d("r19999")}; !reflect.DeepEqual(got, want) {
		t.Fatalf("merge base = %v, want %v", got, want)
	}
}

func BenchmarkGraphMergeBasesLinear(b *testing.B) {
	for _, n := range []int{1_000, 5_000, 20_000} {
		g, heads := linearFork(n)
		b.Run(fmt.Sprint(n), func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				g.MergeBases(heads)
			}
		})
	}
}
