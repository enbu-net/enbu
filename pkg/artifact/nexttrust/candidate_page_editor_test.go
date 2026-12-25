package nexttrust_test

import (
	"bytes"
	"errors"
	"slices"
	"testing"

	"github.com/enbu-net/enbu/pkg/artifact/nexttrust"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
)

func checkDensePageEditor(t *testing.T, f candidateBuilt, members []fixtureMember, b nexttrust.CandidateFixtureBudget) {
	t.Helper()
	owner := &members[0]
	initial := treeEditInitial(f, owner)
	// Choose a synthetic distinct full DeviceID sharing the prefix of a
	// middle seat in the first full page, so split must keep the prefix
	// group on one side. No card/join admission claim is made here.
	ids := make([]nextwire.DeviceID, len(members))
	for i := range members {
		ids[i] = members[i].device.id
	}
	slices.SortFunc(ids, func(a, c nextwire.DeviceID) int { return bytes.Compare(a[:], c[:]) })
	addedID := ids[31]
	addedID[len(addedID)-1] ^= 1
	at, exists := slices.BinarySearchFunc(ids, addedID, func(a, c nextwire.DeviceID) int { return bytes.Compare(a[:], c[:]) })
	if exists || at < 1 || at >= 64 {
		t.Fatal("synthetic full-ID boundary")
	}
	leaf := uint64(1000)
	added := &nextwire.RosterPerson{ID: nextwire.PersonID{}, Name: "synthetic new page member", Rights: []nextwire.RosterRight{nextwire.ReadRight}, Leaf: &leaf, Devices: []nextwire.RosterDevice{{Device: addedID, Approval: nextwire.ApprovalID{99}, State: nextwire.ActiveDevice}}}
	add := &nexttrust.CandidatePageEditInputForTest{Initial: initial, Mode: nexttrust.CandidateMembershipReaderAdmission, Person: added.ID, Device: addedID, Leaf: leaf, Added: added}
	got, err := nexttrust.CandidateEditPagesForTest(t.Context(), f.reader, add, owner.device.signer, b)
	if err != nil || got.RosterChanged != 2 || got.RosterRetained != 15 || got.SeatChanged != 2 || got.SeatRetained != 15 || got.IndexKeyWraps != 33 || got.AuthorReads != 3 || got.VerifyReads != 9 || got.Introduced != 6 {
		t.Fatal(got, err)
	}
	t.Logf("1000→1001 pages: author%d/verify%d selected object reads, %d introduced, retained roster%d/seat%d, authenticated key wraps%d", got.AuthorReads, got.VerifyReads, got.Introduced, got.RosterRetained, got.SeatRetained, got.IndexKeyWraps)
	m := &members[420]
	remove := &nexttrust.CandidatePageEditInputForTest{Initial: initial, Mode: nexttrust.CandidateMembershipReaderRemoval, Person: m.person, Device: m.device.id, Leaf: m.slot, ExpectedApproval: nextwire.ApprovalID{1}}
	got, err = nexttrust.CandidateEditPagesForTest(t.Context(), f.reader, remove, owner.device.signer, b)
	if err != nil || got.RosterChanged != 1 || got.RosterRetained != 15 || got.SeatChanged != 1 || got.SeatRetained != 15 || got.IndexKeyWraps != 32 || got.AuthorReads != 3 || got.VerifyReads != 7 || got.Introduced != 4 {
		t.Fatal(got, err)
	}
	t.Logf("1000→999 pages: author%d/verify%d selected reads, %d introduced, retained roster%d/seat%d, authenticated key wraps%d", got.AuthorReads, got.VerifyReads, got.Introduced, got.RosterRetained, got.SeatRetained, got.IndexKeyWraps)
	malformed := *remove
	malformed.ReuseOldPageKeyForTest = true
	if got, err := nexttrust.CandidateEditPagesForTest(t.Context(), f.reader, &malformed, owner.device.signer, b); got != nil || !errors.Is(err, nexttrust.ErrCandidateMembershipTransition) {
		t.Fatal(got, err)
	}
	reader := &members[1]
	promotion := &nexttrust.CandidatePageEditInputForTest{Initial: initial, Mode: nexttrust.CandidateMembershipWriterPromotion, Person: reader.person, Device: reader.device.id, Leaf: reader.slot, ExpectedApproval: nextwire.ApprovalID{1}, NextApproval: nextwire.ApprovalID{2}}
	got, err = nexttrust.CandidateEditPagesForTest(t.Context(), f.reader, promotion, owner.device.signer, b)
	if err != nil || got.RosterChanged != 1 || got.RosterRetained != 15 || got.SeatChanged != 0 || got.IndexKeyWraps != 32 || got.AuthorReads != 1 || got.VerifyReads != 3 || got.Introduced != 2 {
		t.Fatal(got, err)
	}
	t.Logf("1000 writer-only pages: author%d/verify%d reads, %d introduced, retained roster%d, authenticated key wraps%d", got.AuthorReads, got.VerifyReads, got.Introduced, got.RosterRetained, got.IndexKeyWraps)
}
