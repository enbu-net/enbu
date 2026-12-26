package nexttrust

import (
	"bytes"
	"errors"
	"testing"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
)

func positionalAuthorID(i byte) *nextwire.ObjectID { v := nextwire.ObjectID{i}; return &v }

var positionalAuthorBudget = nextwire.PayloadBudget{MaxBytes: 4096, MaxItems: 128}

func TestPositionalProjectionPreservesOtherPageAndUpperReferences(t *testing.T) {
	t.Parallel()
	old := &nextwire.PathIndexPayload{Upper: [][]*nextwire.ObjectID{{positionalAuthorID(1), positionalAuthorID(2), positionalAuthorID(3), positionalAuthorID(4)}}, Pages: make([]nextwire.ObjectID, 16)}
	for i := range old.Pages {
		old.Pages[i] = nextwire.ObjectID{byte(20 + i)}
	}
	page := nextwire.PathPagePayload{{positionalAuthorID(6)}, {positionalAuthorID(7), positionalAuthorID(8), positionalAuthorID(9), positionalAuthorID(10)}, make([]*nextwire.ObjectID, 16)}
	page[0][0] = positionalAuthorID(6)
	page[2][0] = positionalAuthorID(11)
	oldWire, _ := nextwire.EncodePathIndex(old, 5, positionalAuthorBudget)
	oldPage, _ := nextwire.EncodePathPage(page, 5, positionalAuthorBudget)
	ids := []nextwire.ObjectID{{71}, {72}, {73}, {74}}
	index, nextPage, err := candidateProjectPositional(old, page, nextwire.ObjectID{70}, 5, 1000, ids, positionalAuthorBudget)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(index.Upper[0][3][:], ids[0][:]) || *nextPage[0][0] != ids[1] || *nextPage[1][2] != ids[2] || *nextPage[2][10] != ids[3] {
		t.Fatal("wrong selected positions")
	}
	for i := range old.Pages {
		if index.Pages[i] != old.Pages[i] {
			t.Fatal("projection rewrote unselected page", i)
		}
	}
	for i := range 3 {
		if *index.Upper[0][i] != *old.Upper[0][i] {
			t.Fatal("unselected upper changed", i)
		}
	}
	if *nextPage[2][0] != *page[2][0] {
		t.Fatal("unselected page position changed")
	}
	again, _ := nextwire.EncodePathIndex(old, 5, positionalAuthorBudget)
	againPage, _ := nextwire.EncodePathPage(page, 5, positionalAuthorBudget)
	if !bytes.Equal(again, oldWire) || !bytes.Equal(againPage, oldPage) {
		t.Fatal("mutated immutable prior")
	}
	index.Pages[15] = nextwire.ObjectID{99}
	expected, _ := nextwire.EncodePathIndex(index, 5, positionalAuthorBudget)
	index.Pages[0] = nextwire.ObjectID{98}
	altered, _ := nextwire.EncodePathIndex(index, 5, positionalAuthorBudget)
	if bytes.Equal(expected, altered) {
		t.Fatal("wrong unselected page not committed")
	}
}

func TestPositionalProjectionBoundaryAndUnsupportedHoles(t *testing.T) {
	t.Parallel()
	old := &nextwire.PathIndexPayload{Upper: [][]*nextwire.ObjectID{}, Pages: []nextwire.ObjectID{{1}}}
	ids := []nextwire.ObjectID{{2}, {3}, {4}}
	index, page, err := candidateProjectPositional(old, nil, nextwire.ObjectID{5}, 4, 64, ids, positionalAuthorBudget)
	if err != nil || len(index.Pages) != 2 || index.Pages[0] != old.Pages[0] || *page[0][0] != ids[0] || *page[1][0] != ids[1] || *page[2][0] != ids[2] {
		t.Fatal(index, page, err)
	}
	if v, p, e := candidateProjectPositional(old, nil, nextwire.ObjectID{5}, 4, 128, ids, positionalAuthorBudget); v != nil || p != nil || !errors.Is(e, ErrHandoverUnsupported) {
		t.Fatal("hole", v, p, e)
	}
	if v, p, e := candidateProjectPositional(old, nextwire.PathPagePayload{}, nextwire.ObjectID{5}, 4, 0, ids, positionalAuthorBudget); v != nil || p != nil || !errors.Is(e, ErrReference) {
		t.Fatal("missing rows", v, p, e)
	}
	if v, p, e := candidateProjectPositional(old, nil, nextwire.ObjectID{5}, 4, 256, ids, positionalAuthorBudget); v != nil || p != nil || !errors.Is(e, artifact.ErrInvalid) {
		t.Fatal("capacity", v, p, e)
	}
	scope := &candidateAuthenticatedScope{root: &candidateRootTree{Level: 4}}
	if v, e := candidateAuthoredPositionalIDs(scope, &candidateTreePathPlan{depth: 5}, 256, CandidateFixtureBudget{}); v != nil || !errors.Is(e, ErrHandoverUnsupported) {
		t.Fatal("unsupported depth growth", v, e)
	}
}
