package nexttrust_test

import (
	"errors"
	"testing"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/nextrepo"
	"github.com/enbu-net/enbu/pkg/artifact/nexttrust"
)

func TestCandidateGenericMembershipAuthorRepeatedActualLocalOCI(t *testing.T) {
	t.Parallel()
	x := newGenericMembershipFixture(t)
	a := x.newMember(t, 5)
	b := x.newMember(t, 6)
	c := x.newMember(t, 7)
	admit := func(m *genericMember, name string, commits []nexttrust.CandidateFixtureLocator, generation uint64) {
		change := &nexttrust.CandidateMembershipChange{Mode: nexttrust.CandidateMembershipReaderAdmission, Participant: m.join.Device, Join: &nexttrust.CandidateReaderApproval{Join: m.join.Locator, ExpectedDevice: m.join.Device, ExpectedNonce: m.join.Nonce, Name: name}, Commits: commits}
		plan := x.apply(t, change, generation)
		m.approval = plan.NewApproval
		if plan.RekeyPending {
			t.Fatal("admission unexpectedly rekeys old material")
		}
		x.recipient(t, m, false)
	}
	admit(a, "reader-a", []nexttrust.CandidateFixtureLocator{x.f.creation.Locator}, 2)
	admit(b, "reader-b", nil, 3)
	x.recipient(t, a, false)
	promote := &nexttrust.CandidateMembershipChange{Mode: nexttrust.CandidateMembershipWriterPromotion, Participant: b.join.Device, ExpectedApproval: b.approval}
	plan := x.apply(t, promote, 3)
	b.approval = plan.NewApproval
	x.recipient(t, b, true)
	admit(c, "reader-c", nil, 4)
	x.recipient(t, a, false)
	x.recipient(t, b, true)
	oldReceipt := x.prior
	oldLocs := x.currentLocs()
	remove := &nexttrust.CandidateMembershipChange{Mode: nexttrust.CandidateMembershipReaderRemoval, Participant: a.join.Device, ExpectedApproval: a.approval}
	removal := x.apply(t, remove, 5)
	if !removal.RekeyPending {
		t.Fatal("known current blob must still need lazy rekey")
	}
	x.recipient(t, b, true)
	x.recipient(t, c, false)
	i := x.f.input.Initial
	i.Identity = nil
	// Previously issued exact material is still readable from the old
	// retained root, never an erasure claim.
	oldReader := x.localReader(t, oldLocs)
	prior, err := nexttrust.CheckCandidateMembershipRecipient(t.Context(), oldReader, &nexttrust.CandidateMembershipRecipientInput{Initial: i, Receipt: oldReceipt, Device: a.join.Device, Identity: a.identity, Version: x.f.creation.Version}, x.f.budget.Fixture)
	if err != nil || prior.Material == nil || prior.Material.VerifiedBytes != uint64(len(x.f.data)) {
		t.Fatal(prior, err)
	}
	reader := x.localReader(t, x.currentLocs())
	if got, err := nexttrust.CheckCandidateMembershipRecipient(t.Context(), reader, &nexttrust.CandidateMembershipRecipientInput{Initial: i, Receipt: x.prior, Device: a.join.Device, Identity: a.identity, Version: x.f.creation.Version}, x.f.budget.Fixture); got != nil || !errors.Is(err, artifact.ErrAuthority) {
		t.Fatal(got, err)
	}
	extra := &nexttrust.CandidateMembershipChange{Mode: nexttrust.CandidateMembershipWriterPromotion, Participant: c.join.Device, ExpectedApproval: c.approval}
	source, _ := x.changeSource(t, extra)
	if got, err := nextrepo.PrepareCandidateMembershipTransition(t.Context(), source, &x.f.input.Initial, &x.f.input.InitialCoverage, x.prior, extra, x.f.device.signer, x.f.budget); got != nil || !errors.Is(err, nexttrust.ErrHandoverUnsupported) {
		t.Fatal(got, err)
	}
}
