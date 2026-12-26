package nexttrust

import (
	"bytes"
	"errors"
	"testing"

	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
)

func TestPositionalGrowthProjection(t *testing.T) {
	t.Parallel()
	b := nextwire.PayloadBudget{MaxBytes: 1 << 20, MaxItems: 1024}
	oldRoot, root, promoted := nextwire.ObjectID{1}, nextwire.ObjectID{2}, nextwire.ObjectID{3}
	for _, depth := range []uint64{1, 2, 3, 4, 5} {
		index := &nextwire.PathIndexPayload{Upper: [][]*nextwire.ObjectID{}, Pages: make([]nextwire.ObjectID, max(uint64(1), candidateWidth(depth)/64))}
		for i := range index.Pages {
			index.Pages[i] = nextwire.ObjectID{byte(i + 10)}
		}
		if depth == 5 {
			index.Upper = [][]*nextwire.ObjectID{{positionalAuthorID(100), positionalAuthorID(101), positionalAuthorID(102), positionalAuthorID(103)}}
		}
		var prior nextwire.PathPagePayload
		if depth <= 3 {
			prior = nextwire.PathPagePayload{{&oldRoot}}
			for l := uint64(1); l < depth; l++ {
				row := make([]*nextwire.ObjectID, candidateWidth(l))
				for i := range row {
					row[i] = positionalAuthorID(byte(10*l + uint64(i)))
				}
				prior = append(prior, row)
			}
		}
		ids := make([]nextwire.ObjectID, depth)
		for i := range ids {
			ids[i] = nextwire.ObjectID{byte(70 + i)}
		}
		before, err := nextwire.EncodePathIndex(index, depth, b)
		if err != nil {
			t.Fatal(depth, err)
		}
		var oldPage []byte
		if prior != nil {
			oldPage, err = nextwire.EncodePathPage(prior, depth, b)
			if err != nil {
				t.Fatal(depth, err)
			}
		}
		next, pages, err := candidateProjectGrowth(index, prior, oldRoot, root, promoted, depth, candidateWidth(depth), ids, b)
		if err != nil {
			t.Fatal(depth, err)
		}
		wantPages := 1
		if depth == 3 {
			wantPages = 2
		}
		if len(pages) != wantPages {
			t.Fatal(depth, "changed pages", len(pages))
		}
		if depth <= 2 {
			if *pages[0].rows[0][0] != root || *pages[0].rows[1][0] != promoted || *pages[0].rows[1][1] != ids[0] {
				t.Fatal(depth, "root promotion")
			}
			for l := 1; l < len(prior); l++ {
				for i, id := range prior[l] {
					if *pages[0].rows[l+1][i] != *id {
						t.Fatal(depth, "changed old child")
					}
				}
			}
		} else if depth == 3 {
			if pages[0].ordinal != 0 || pages[1].ordinal != 1 || *pages[0].rows[0][0] != promoted {
				t.Fatal(depth, "promoted first page")
			}
			for l := 1; l < len(prior); l++ {
				for i, id := range prior[l] {
					if *pages[0].rows[l][i] != *id {
						t.Fatal(depth, "changed old child")
					}
				}
			}
		} else {
			if *next.Upper[0][0] != promoted || *next.Upper[0][1] != ids[0] {
				t.Fatal(depth, "new upper")
			}
			for i, p := range index.Pages {
				if next.Pages[i] != p {
					t.Fatal(depth, "changed retained page")
				}
			}
			for l, row := range index.Upper {
				for i, id := range row {
					if *next.Upper[l+1][i] != *id {
						t.Fatal(depth, "changed retained upper")
					}
				}
			}
		}
		for _, p := range pages {
			if _, err := nextwire.EncodePathPage(p.rows, depth+1, b); err != nil {
				t.Fatal(depth, err)
			}
		}
		target := pages[len(pages)-1]
		got, err := nextwire.SelectedPath(next, target.rows, root, depth+1, candidateWidth(depth), b)
		if err != nil || len(got) != len(ids) {
			t.Fatal(depth, got, err)
		}
		for i, id := range ids {
			if got[i] != id {
				t.Fatal(depth, "wrong target", i)
			}
		}
		after, _ := nextwire.EncodePathIndex(index, depth, b)
		if !bytes.Equal(before, after) {
			t.Fatal(depth, "prior index mutated")
		}
		if prior != nil {
			after, _ = nextwire.EncodePathPage(prior, depth, b)
			if !bytes.Equal(oldPage, after) {
				t.Fatal(depth, "prior page mutated")
			}
		}
	}
}
func TestPositionalGrowthRejectsUnsupportedBoundary(t *testing.T) {
	t.Parallel()
	b := nextwire.PayloadBudget{MaxBytes: 4096, MaxItems: 128}
	index := &nextwire.PathIndexPayload{Upper: [][]*nextwire.ObjectID{}, Pages: []nextwire.ObjectID{{1}}}
	ids := []nextwire.ObjectID{{3}}
	oldRoot, root, promoted := nextwire.ObjectID{1}, nextwire.ObjectID{2}, nextwire.ObjectID{4}
	prior := nextwire.PathPagePayload{{&oldRoot}}
	for _, slot := range []uint64{0, 3, 5, 16} {
		if v, p, e := candidateProjectGrowth(index, prior, oldRoot, root, promoted, 1, slot, ids, b); v != nil || p != nil || !errors.Is(e, ErrHandoverUnsupported) {
			t.Fatal(slot, e)
		}
	}
	if v, p, e := candidateProjectGrowth(index, prior, nextwire.ObjectID{9}, root, promoted, 1, 4, ids, b); v != nil || p != nil || !errors.Is(e, ErrReference) {
		t.Fatal("wrong prior root", e)
	}
	if v, p, e := candidateProjectGrowth(index, nil, oldRoot, root, promoted, 4, 256, make([]nextwire.ObjectID, 4), b); v != nil || p != nil || !errors.Is(e, ErrHandoverUnsupported) {
		t.Fatal("missing dense pages", e)
	}
	if e := candidateGrowthBoundary(index, 32, 0, b); !errors.Is(e, ErrHandoverUnsupported) {
		t.Fatal("overflow", e)
	}
}
