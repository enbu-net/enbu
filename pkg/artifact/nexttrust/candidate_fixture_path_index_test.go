package nexttrust_test

import (
	"errors"
	"fmt"
	"slices"
	"testing"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/nexttrust"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
)

// Independent fixture writer for the proposed sparse page-ordinal shape.
type fixtureNodePosition struct{ depth, index uint64 }

func fixtureSparsePaths(t *testing.T, r *nexttrust.RootProof, scope nextwire.ScopeID, members []fixtureMember, root nextwire.ObjectID, refs map[fixtureNodePosition]nextwire.ObjectID, opt multiFixtureOptions) ([][]byte, nextwire.ObjectID) {
	t.Helper()
	sub := uint64(0)
	if opt.depth > 3 {
		sub = opt.depth - 3
	}
	upper := [][]*nextwire.ObjectID{}
	for l := uint64(1); l < sub; l++ {
		upper = append(upper, fixturePathRow(refs, l, 0, 1<<(2*l)))
	}
	ordinals := map[uint64]bool{}
	for i := range members {
		ordinals[members[i].slot/64] = true
	}
	keys := make([]uint64, 0, len(ordinals))
	for ord := range ordinals {
		keys = append(keys, ord)
	}
	slices.Sort(keys)
	pages := []any{}
	objects := [][]byte{}
	for n, ord := range keys {
		if opt.positional && ord != uint64(n) {
			t.Fatal("positional fixture requires dense occupied subtree ordinals", ord, n)
		}
		if opt.missingPathPage && ord == members[1].slot/64 {
			continue
		}
		rows := [][]*nextwire.ObjectID{}
		for l := sub; l < opt.depth; l++ {
			width := uint64(1) << (2 * (l - sub))
			if l == 0 {
				id := root
				if opt.wrongPageRoot {
					id[0] ^= 1
				}
				rows = append(rows, []*nextwire.ObjectID{&id})
			} else {
				rows = append(rows, fixturePathRow(refs, l, ord*width, width))
			}
		}
		p, id := fixturePack(t, r, scope, nextwire.PathPage, fixtureEncode(t, rows))
		objects = append(objects, p)
		if opt.positional {
			pages = append(pages, id)
		} else {
			pages = append(pages, []any{ord, id})
			if opt.duplicateOrdinal {
				pages = append(pages, []any{ord, id})
			}
		}
	}
	index, id := fixturePack(t, r, scope, nextwire.PathIndex, fixtureEncode(t, []any{upper, pages}))
	return append(objects, index), id
}
func fixturePathRow(refs map[fixtureNodePosition]nextwire.ObjectID, depth, start, width uint64) []*nextwire.ObjectID {
	row := make([]*nextwire.ObjectID, width)
	for i := range row {
		if id, ok := refs[fixtureNodePosition{depth, start + uint64(i)}]; ok {
			v := id
			row[i] = &v
		}
	}
	return row
}

func TestCandidateSparseIndexedPathMatchesDirect(t *testing.T) {
	t.Parallel()
	for _, depth := range []uint64{2, 3, 5} {
		t.Run(fmt.Sprint(depth), func(t *testing.T) {
			t.Parallel()
			f := buildMultiFixture(t, multiFixtureOptions{depth: depth, indexed: true})
			indexed, err := nexttrust.RunCandidateFixtureReplay(t.Context(), f.reader, &f.in, candidateBudget)
			if err != nil || indexed == nil || indexed.IndexedPathLoads != 1 || indexed.IndexedPathPageLoads != 2 || indexed.ReaderHPKEOpens != int(depth) || indexed.RoleTreeObjects != 2*int(depth) {
				t.Fatal(indexed, err)
			}
			f.in.PathMode = nexttrust.CandidateFixtureDirectPath
			direct, err := nexttrust.RunCandidateFixtureReplay(t.Context(), f.reader, &f.in, candidateBudget)
			if err != nil || direct == nil || direct.ViewDigest != indexed.ViewDigest || direct.IndexedPathLoads != 0 || direct.IndexedPathPageLoads != 0 || direct.RoleRosterPages != indexed.RoleRosterPages {
				t.Fatal(direct, err)
			}
		})
	}
}
func TestCandidateSparseIndexedPathRejectsHintWithoutFallback(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name string
		opt  multiFixtureOptions
		want error
	}{
		{"different exact existing node", multiFixtureOptions{depth: 5, indexed: true, wrongHint: true}, nexttrust.ErrReference},
		{"omitted selected hint", multiFixtureOptions{depth: 5, indexed: true, missingHint: true}, nexttrust.ErrReference},
		{"missing sparse page ordinal", multiFixtureOptions{depth: 5, indexed: true, missingPathPage: true}, nexttrust.ErrReference},
		{"duplicate ordinal", multiFixtureOptions{depth: 5, indexed: true, duplicateOrdinal: true}, artifact.ErrInvalid},
		{"wrong root row", multiFixtureOptions{depth: 2, indexed: true, wrongPageRoot: true}, nexttrust.ErrReference},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			f := buildMultiFixture(t, c.opt)
			out, err := nexttrust.RunCandidateFixtureReplay(t.Context(), f.reader, &f.in, candidateBudget)
			if out != nil || !errors.Is(err, c.want) {
				t.Fatal(out, err)
			}
			// The malformed acceleration hint cannot silently turn into a direct
			// traversal, but a deliberately explicit direct strategy may work.
			f.in.PathMode = nexttrust.CandidateFixtureDirectPath
			direct, err := nexttrust.RunCandidateFixtureReplay(t.Context(), f.reader, &f.in, candidateBudget)
			if direct == nil || err != nil || direct.IndexedPathLoads != 0 {
				t.Fatal(direct, err)
			}
		})
	}
}
func TestCandidateSparsePageOrdinalWireOverhead(t *testing.T) {
	t.Parallel()
	for _, c := range []struct{ n, want int }{{16, 32}, {47, 117}} {
		dense := make([]nextwire.ObjectID, c.n)
		sparse := make([]any, c.n)
		for i := range dense {
			dense[i][0] = byte(i)
			sparse[i] = []any{uint64(i), dense[i]}
		}
		if got := len(fixtureEncode(t, sparse)) - len(fixtureEncode(t, dense)); got != c.want {
			t.Fatal(got, c.want)
		}
	}
	sparse := fixtureEncode(t, []any{uint64(1<<58) - 1, nextwire.ObjectID{1}})
	// 1 array header + 9 uint bytes + 34-byte SHA256 reference.
	if len(sparse) != 44 {
		t.Fatal(len(sparse))
	}
}
