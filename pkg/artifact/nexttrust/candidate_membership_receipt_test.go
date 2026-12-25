package nexttrust_test

import (
	"errors"
	"testing"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/nextfixtureoci"
	"github.com/enbu-net/enbu/pkg/artifact/nextrepo"
	"github.com/enbu-net/enbu/pkg/artifact/nexttrust"
)

func TestCandidateAuthorityMembershipReceiptAcrossActualChanges(t *testing.T) {
	t.Parallel()
	f := buildActualRemovalAuthor(t)
	a := f.promotion.admission
	ctx := t.Context()
	remove, err := nextrepo.PrepareCandidateReaderRemoval(ctx, f.source, &f.request, a.first.device.signer, a.first.budget)
	if err != nil {
		t.Fatal(err)
	}
	all := append(append([]nexttrust.CandidateFixtureBundle{}, f.bundles...), remove.Bundles...)
	_, locs, err := nexttrust.BuildCandidateFixtureReader(all, nexttrust.CandidateFixtureReaderBudget{MaxRoots: 16, MaxObjects: 160, MaxBytes: 64 << 20})
	if err != nil {
		t.Fatal(err)
	}
	r := newPublishingRegistry()
	pub, host := useFixturePublisher(t, r)
	pb := publicationBudget(16, nextfixtureoci.ReuseUploadedBlobInOperation)
	bind := make([]nexttrust.CandidateOCIRootBinding, 0, 16)
	for i, order := range [][]int{{0, 1, 2, 3, 4, 5, 6}, {8, 9, 7}, {11, 12, 10}, {14, 15, 13}} {
		bs := make([]nexttrust.CandidateFixtureBundle, 0, len(order))
		ll := make([]nexttrust.CandidateFixtureLocator, 0, len(order))
		for _, j := range order {
			bs = append(bs, all[j])
			ll = append(ll, locs[j])
		}
		v, err := pub.Publish(ctx, bs, ll, pb)
		if err != nil {
			t.Fatal(i, err)
		}
		bind = append(bind, v.Bindings...)
	}
	reader, err := nextfixtureoci.NewLocalReader(host, testControlRepo, testDataRepo, bind, pb.Roots)
	if err != nil {
		t.Fatal(err)
	}
	b := a.first.budget.Fixture
	init := &a.first.input.Initial
	coverage := &a.first.input.InitialCoverage
	prior, err := nexttrust.VerifyCandidateGenesisPin(ctx, reader, init, coverage, b)
	if err != nil {
		t.Fatal(err)
	}
	pinned, changed, err := nexttrust.ApplyCandidatePin(nil, prior, 0)
	if err != nil || !changed {
		t.Fatal(pinned, changed, err)
	}
	changes := []nexttrust.CandidateMembershipChange{
		{Mode: nexttrust.CandidateMembershipReaderAdmission, Participant: a.join.Device, Join: &a.request.Approval, Commits: []nexttrust.CandidateFixtureLocator{a.first.creation.Locator}},
		{Mode: nexttrust.CandidateMembershipWriterPromotion, Participant: a.join.Device, ExpectedApproval: f.promotion.request.ExpectedApproval},
		{Mode: nexttrust.CandidateMembershipReaderRemoval, Participant: a.join.Device, ExpectedApproval: f.request.ExpectedApproval},
	}
	cuts := []nexttrust.CandidateFixtureCut{f.promotion.prior.Cut, f.prior.Cut, remove.Cut}
	for i := range changes {
		// No recipient identity or member signing key is supplied to this
		// authority receipt API. Recipient-side tests remain separate.
		m0, n0, _ := r.counts()
		receipt, err := nexttrust.VerifyCandidateMembershipPin(ctx, reader, init, coverage, prior, &changes[i], &cuts[i], b)
		if err != nil {
			t.Fatal(i, err)
		}
		value, err := receipt.MembershipValue()
		if err != nil || value.Sequence != uint64(i+1) || value.Anchor != cuts[i].Anchor.Owner {
			t.Fatal(i, value, err)
		}
		pinned, changed, err = nexttrust.ApplyCandidatePin(pinned, receipt, pinned.LocalGeneration)
		if err != nil || !changed || pinned.Value != value {
			t.Fatal(i, pinned, changed, err)
		}
		m1, n1, _ := r.counts()
		t.Logf("authority-only membership receipt %d: %d manifest GETs, %d blob GETs", i+1, m1-m0, n1-n0)
		if i == 1 {
			bad := changes[i]
			bad.ExpectedApproval[0] ^= 1
			if got, err := nexttrust.VerifyCandidateMembershipPin(ctx, reader, init, coverage, prior, &bad, &cuts[i], b); got != nil || !errors.Is(err, artifact.ErrAuthority) {
				t.Fatal(got, err)
			}
		}
		prior = receipt
	}
	if pinned.Value.Sequence != 3 || pinned.LocalGeneration != 4 {
		t.Fatal(pinned)
	}
	if got, err := nexttrust.VerifyCandidateMembershipPin(ctx, reader, init, coverage, &nexttrust.CandidatePinReceipt{}, &changes[2], &cuts[2], b); got != nil || !errors.Is(err, artifact.ErrInvalid) {
		t.Fatal(got, err)
	}
	if got, err := nexttrust.VerifyCandidateMembershipPin(ctx, reader, init, coverage, prior, &changes[2], &cuts[2], b); got != nil || err == nil {
		t.Fatal(got, err)
	}
}
