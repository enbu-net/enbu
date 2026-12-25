package nexttrust_test

import (
	"crypto/sha512"
	"errors"
	"testing"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/nextrepo"
	"github.com/enbu-net/enbu/pkg/artifact/nexttrust"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
)

func TestCandidateGenericSelectiveRekeyProgressRestart(t *testing.T) {
	t.Parallel()
	x := newGenericMembershipFixture(t)
	x.f.budget.MaxChunks = 4
	x.f.budget.Fixture.Material.MaxChunks = 10
	x.f.budget.Fixture.Material.MaxRequests = 4
	x.f.budget.Fixture.Material.MaxFetchedBytes = 64 << 20
	a := x.newMember(t, 8)
	b := x.newMember(t, 9)
	x.admit(t, a, "reader-one", []nexttrust.CandidateFixtureLocator{x.f.creation.Locator}, 2)
	secondData := []byte("second distinct synthetic old blob")
	second := x.create(t, "second", secondData, true)
	x.admit(t, b, "reader-two", []nexttrust.CandidateFixtureLocator{second.Locator}, 3)
	oldReceipt := x.prior
	oldLocs := x.currentLocs()
	checkGenericRekeyRecipient(t, x, a, oldReceipt, oldLocs, second.Version, secondData, false)
	remove := &nexttrust.CandidateMembershipChange{Mode: nexttrust.CandidateMembershipReaderRemoval, Participant: a.join.Device, ExpectedApproval: a.approval}
	plan := x.apply(t, remove, 4)
	if !plan.RekeyPending {
		t.Fatal("expected old live material pending")
	}
	checkMembershipRekeyProgress(t, x, 2, 2)
	freshData := []byte("new post-removal inline value")
	fresh := x.create(t, "fresh", freshData, false)
	rekeyFirst := &nexttrust.CandidateMembershipChange{Mode: nexttrust.CandidateMembershipMaterialRekey, RekeyVersions: []nextwire.VersionID{x.f.creation.Version}, Commits: []nexttrust.CandidateFixtureLocator{fresh.Locator}}
	x.interrupt = true
	if plan = x.apply(t, rekeyFirst, 4); !plan.RekeyPending {
		t.Fatal("remaining second version must not appear done")
	}
	checkMembershipRekeyProgress(t, x, 2, 1)
	checkGenericRekeyRecipient(t, x, b, x.prior, x.currentLocs(), x.f.creation.Version, x.f.data, false)
	checkGenericRekeyRecipient(t, x, b, x.prior, x.currentLocs(), second.Version, secondData, false)
	checkGenericRekeyRecipient(t, x, b, x.prior, x.currentLocs(), fresh.Version, freshData, false)
	// Restart from retained actual signed authority history after partial
	// rekey. The old live memory receipt is not used.
	x.restart(t)
	checkMembershipRekeyProgress(t, x, 2, 1)
	invalid := &nexttrust.CandidateMembershipChange{Mode: nexttrust.CandidateMembershipMaterialRekey, RekeyVersions: []nextwire.VersionID{x.f.creation.Version}}
	source, _ := x.changeSource(t, invalid)
	if got, err := nextrepo.PrepareCandidateMembershipTransition(t.Context(), source, &x.f.input.Initial, &x.f.input.InitialCoverage, x.prior, invalid, x.f.device.signer, x.f.budget); got != nil || !errors.Is(err, nexttrust.ErrCandidateMembershipTransition) {
		t.Fatal(got, err)
	}
	secondRekey := &nexttrust.CandidateMembershipChange{Mode: nexttrust.CandidateMembershipMaterialRekey, RekeyVersions: []nextwire.VersionID{second.Version}}
	if plan = x.apply(t, secondRekey, 4); plan.RekeyPending {
		t.Fatal("both selected versions now verified")
	}
	checkMembershipRekeyProgress(t, x, 2, 0)
	x.restart(t)
	checkMembershipRekeyProgress(t, x, 2, 0)
	checkGenericRekeyRecipient(t, x, a, oldReceipt, oldLocs, second.Version, secondData, false)
	i := x.f.input.Initial
	i.Identity = nil
	if got, err := nexttrust.CheckCandidateMembershipRecipient(t.Context(), x.localReader(t, x.currentLocs()), &nexttrust.CandidateMembershipRecipientInput{Initial: i, Receipt: x.prior, Device: a.join.Device, Identity: a.identity, Version: second.Version}, x.f.budget.Fixture); got != nil || !errors.Is(err, artifact.ErrAuthority) {
		t.Fatal(got, err)
	}
	promote := &nexttrust.CandidateMembershipChange{Mode: nexttrust.CandidateMembershipWriterPromotion, Participant: b.join.Device, ExpectedApproval: b.approval}
	x.apply(t, promote, 4)
	checkGenericRekeyRecipient(t, x, b, x.prior, x.currentLocs(), fresh.Version, freshData, true)
}
func checkMembershipRekeyProgress(t *testing.T, x *genericMembershipFixture, total, remaining int) {
	t.Helper()
	p, err := x.prior.MembershipRekeyProgress()
	if err != nil || p.Total != total || p.Remaining != remaining {
		t.Fatal(p, err)
	}
	pending, err := x.prior.MembershipRekeyPending()
	if err != nil || pending != (remaining > 0) {
		t.Fatal(pending, err)
	}
}
func checkGenericRekeyRecipient(t *testing.T, x *genericMembershipFixture, m *genericMember, r *nexttrust.CandidatePinReceipt, locs []nexttrust.CandidateFixtureLocator, version nextwire.VersionID, data []byte, writer bool) {
	t.Helper()
	i := x.f.input.Initial
	i.Identity = nil
	got, err := nexttrust.CheckCandidateMembershipRecipient(t.Context(), x.localReader(t, locs), &nexttrust.CandidateMembershipRecipientInput{Initial: i, Receipt: r, Device: m.join.Device, Identity: m.identity, Version: version}, x.f.budget.Fixture)
	if err != nil || got.CanWrite != writer || got.Material == nil || got.Material.Digest != artifact.Digest(sha512.Sum384(data)) {
		t.Fatal(got, err)
	}
}
