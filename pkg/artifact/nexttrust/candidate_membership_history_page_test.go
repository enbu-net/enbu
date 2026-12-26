package nexttrust

import (
	"bytes"
	"testing"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
)

func membershipHistoryTestGroup(marker byte, n int) candidateFirstHistoryGroup {
	g := candidateFirstHistoryGroup{Commit: nextwire.StatementID{marker}, Author: nextwire.DeviceID{0xaf}, EditCount: uint64(n), Edits: make([]candidateFirstHistoryEdit, n)}
	for i := range g.Edits {
		id := nextwire.ArtifactID{byte(255 - i%256), byte(i / 256)}
		op := candidateHistorySet
		if i%2 != 0 {
			op = candidateHistoryDelete
		}
		g.Edits[i] = candidateFirstHistoryEdit{Artifact: id, Operation: op}
	}
	return g
}
func TestCandidateMembershipHistoryOnePageCanonicalBounds(t *testing.T) {
	t.Parallel()
	prev := nextwire.ObjectID{9}
	reported := uint64(12345)
	header := candidateFirstHistoryPage{Under: nextwire.RecordRef{Statement: nextwire.StatementID{4}, Object: nextwire.ObjectID{8}}, Term: 3, Seq: 7, Previous: &prev, AcceptedAt: &reported}
	check := func(groups []candidateFirstHistoryGroup, wantOmitted uint64, wantCount, wantEdits int) candidateFirstHistoryPage {
		t.Helper()
		raw, err := candidateMembershipCanonicalHistoryPage(&header, groups)
		if err != nil || len(raw) > 64<<10 {
			t.Fatal("summary invalid", len(raw), err)
		}
		var page candidateFirstHistoryPage
		if err = artifact.DecodeBounded(raw, &page, 64<<10); err != nil {
			t.Fatal(err)
		}
		if page.Under != header.Under || page.Term != 3 || page.Seq != 7 || page.Previous == nil || *page.Previous != prev || page.AcceptedAt == nil || *page.AcceptedAt != reported || page.Omitted != wantOmitted || len(page.Groups) != wantCount {
			t.Fatal("header/count", page.Omitted, len(page.Groups))
		}
		n := 0
		for i, g := range page.Groups {
			n += len(g.Edits)
			if i > 0 && bytes.Compare(page.Groups[i-1].Commit[:], g.Commit[:]) >= 0 {
				t.Fatal("digest sort")
			}
			if g.Edits != nil && g.EditCount != uint64(len(g.Edits)) {
				t.Fatal("partial group")
			}
		}
		if n != wantEdits {
			t.Fatal("described total", n)
		}
		t.Logf("input groups%d omitted%d retained%d described%d plaintext bytes%d", len(groups), page.Omitted, len(page.Groups), n, len(raw))
		return page
	}
	// Manual canonical CBOR array vector, independent of the
	// history-page struct encoder, retains the signed edit order.
	g2, g1 := membershipHistoryTestGroup(2, 2), membershipHistoryTestGroup(1, 1)
	raw, err := candidateMembershipCanonicalHistoryPage(&header, []candidateFirstHistoryGroup{g2, g1})
	manual, encErr := artifact.EncodeBounded([]any{header.Under, uint64(3), uint64(7), prev, reported, uint64(0), []any{
		[]any{g1.Commit, g1.Author, nil, uint64(1), []any{[]any{g1.Edits[0].Artifact, "set"}}},
		[]any{g2.Commit, g2.Author, nil, uint64(2), []any{[]any{g2.Edits[0].Artifact, "set"}, []any{g2.Edits[1].Artifact, "delete"}}},
	}}, 64<<10)
	if err != nil || encErr != nil || !bytes.Equal(raw, manual) {
		t.Fatal("independent canonical vector", err, encErr)
	}
	singles := make([]candidateFirstHistoryGroup, 65)
	full := make([]candidateFirstHistoryGroup, 64)
	for i := range singles {
		singles[i] = membershipHistoryTestGroup(byte(65-i), 1)
	}
	for i := range full {
		full[i] = membershipHistoryTestGroup(byte(64-i), 16)
	}
	page := check(singles, 1, 64, 64)
	if page.Groups[0].Commit[0] != 2 || page.Groups[63].Commit[0] != 65 {
		t.Fatal("prefix omitted")
	}
	check(full, 0, 64, 1024)
	page = check([]candidateFirstHistoryGroup{membershipHistoryTestGroup(3, 1), membershipHistoryTestGroup(1, 600), membershipHistoryTestGroup(2, 500)}, 1, 2, 501)
	if page.Groups[0].Commit[0] != 2 {
		t.Fatal("discarded partial prefix")
	}
	page = check([]candidateFirstHistoryGroup{membershipHistoryTestGroup(2, 1), membershipHistoryTestGroup(1, 1025)}, 0, 2, 1)
	if page.Groups[0].EditCount != 1025 || page.Groups[0].Edits != nil {
		t.Fatal("oversized group partially retained")
	}
	fullOversized := membershipHistoryTestGroup(1, 1025)
	countOnly := fullOversized
	countOnly.Edits = nil
	raw1, e1 := candidateMembershipCanonicalHistoryPage(&header, []candidateFirstHistoryGroup{fullOversized})
	raw2, e2 := candidateMembershipCanonicalHistoryPage(&header, []candidateFirstHistoryGroup{countOnly})
	if e1 != nil || e2 != nil || !bytes.Equal(raw1, raw2) {
		t.Fatal("bounded detail allocation changed canonical summary", e1, e2)
	}

	// Inputs remain unchanged, and duplicate statement / invalid
	// group count are not silently normalized.
	if len(full[0].Edits) != 16 || full[0].Commit[0] != 64 {
		t.Fatal("mutated input")
	}
	if _, e := candidateMembershipCanonicalHistoryPage(&header, []candidateFirstHistoryGroup{g1, g1}); e == nil {
		t.Fatal("duplicate group")
	}
	g1.EditCount++
	if _, e := candidateMembershipCanonicalHistoryPage(&header, []candidateFirstHistoryGroup{g1}); e == nil {
		t.Fatal("invalid edit count")
	}
}
