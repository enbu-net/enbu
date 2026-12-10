package app

import (
	"maps"
	"slices"
	"testing"

	"github.com/enbu-net/enbu/pkg/wsp"
	"github.com/opencontainers/go-digest"
)

// A takeover listing a merge keeps the path from it down to the floor, not
// the merge's other parent, which never reaches the floor.
func TestKeptRevisionsLeavesASideBranchOfAListedMerge(t *testing.T) {
	t.Parallel()
	id := func(s string) digest.Digest { return digest.SHA384.FromString(s) }
	g := wsp.NewGraph()
	g.Add(id("old"), nil)
	g.Add(id("floor"), []digest.Digest{id("old")})
	g.Add(id("side"), []digest.Digest{id("old")})
	g.Add(id("merge"), []digest.Digest{id("floor"), id("side")})
	got := slices.Sorted(maps.Keys(keptRevisions(g, id("merge"), id("floor"))))
	want := []digest.Digest{id("floor"), id("merge")}
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Fatalf("kept %v, want %v", got, want)
	}
}
