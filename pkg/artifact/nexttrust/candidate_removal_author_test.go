package nexttrust_test

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"testing"

	"github.com/enbu-net/enbu/pkg/artifact/nextwire"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/nextfixtureoci"
	"github.com/enbu-net/enbu/pkg/artifact/nextrepo"
	"github.com/enbu-net/enbu/pkg/artifact/nexttrust"
)

type actualRemovalAuthorFixture struct {
	promotion *actualPromotionFixture
	prior     *nexttrust.CandidateWriterPromotionPlan
	request   nexttrust.CandidateReaderRemovalInput
	bundles   []nexttrust.CandidateFixtureBundle
	source    *nexttrust.CandidateFixtureReader
}

func buildActualRemovalAuthor(t *testing.T) *actualRemovalAuthorFixture {
	t.Helper()
	f := buildActualPromotion(t, true)
	a := f.admission
	ctx := t.Context()
	plan, err := nextrepo.PrepareCandidateWriterPromotion(ctx, f.source, &f.request, a.first.device.signer, a.first.budget)
	if err != nil {
		t.Fatal(err)
	}
	bundles := append(append([]nexttrust.CandidateFixtureBundle{}, f.bundles...), plan.Bundles...)
	source, _, err := nexttrust.BuildCandidateFixtureReader(bundles, nexttrust.CandidateFixtureReaderBudget{MaxRoots: 13, MaxObjects: 128, MaxBytes: 64 << 20})
	if err != nil {
		t.Fatal(err)
	}
	in := &nexttrust.CandidateAuthoredPromotionInput{Request: f.request, Cut: plan.Cut, ParticipantIdentity: a.input.ParticipantIdentity}
	obs, err := nexttrust.CheckCandidateAuthoredPromotion(ctx, source, in, a.first.budget.Fixture)
	checkActualPromotion(t, f, plan, obs, err)
	req := nexttrust.CandidateReaderRemovalInput{Promotion: f.request, Previous: plan.Cut, Participant: a.join.Device, ExpectedApproval: obs.NewApproval}
	return &actualRemovalAuthorFixture{promotion: f, prior: plan, request: req, bundles: bundles, source: source}
}
func TestCandidateActualImmediateReaderRemovalLocalOCI(t *testing.T) {
	t.Parallel()
	f := buildActualRemovalAuthor(t)
	a := f.promotion.admission
	ctx := t.Context()
	plan, err := nextrepo.PrepareCandidateReaderRemoval(ctx, f.source, &f.request, a.first.device.signer, a.first.budget)
	if err != nil {
		t.Fatal(err)
	}
	if plan.Generation != 3 || plan.Removed != a.join.Device || !plan.RekeyPending {
		t.Fatal(plan.Generation)
	}
	old, newObjects := f.prior.Bundles[1].Objects, plan.Bundles[1].Objects
	if len(old) != len(newObjects) || bytes.Equal(old[1], newObjects[1]) {
		t.Fatal("history index not re-encrypted")
	}
	for i := 2; i < len(old); i++ {
		if !bytes.Equal(old[i], newObjects[i]) {
			t.Fatal("previously known history/material changed", i)
		}
	}
	for _, raw := range plan.Bundles[0].Objects {
		if bytes.Equal(raw, a.participant.wire) {
			t.Fatal("removed card retained in new root")
		}
	}
	in := &nexttrust.CandidateAuthoredRemovalInput{Request: f.request, Cut: plan.Cut, RemovedIdentity: a.input.ParticipantIdentity}
	all := append(append([]nexttrust.CandidateFixtureBundle{}, f.bundles...), plan.Bundles...)
	source, locs, err := nexttrust.BuildCandidateFixtureReader(all, nexttrust.CandidateFixtureReaderBudget{MaxRoots: 16, MaxObjects: 160, MaxBytes: 64 << 20})
	if err != nil {
		t.Fatal(err)
	}
	got, err := nexttrust.CheckCandidateAuthoredRemoval(ctx, source, in, a.first.budget.Fixture)
	checkActualImmediateRemoval(t, a, got, err)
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
	got, err = nexttrust.CheckCandidateAuthoredRemoval(ctx, reader, in, a.first.budget.Fixture)
	checkActualImmediateRemoval(t, a, got, err)
	c := r.publicationCounts()
	m, n, other := r.counts()
	if other != 0 {
		t.Fatal(other)
	}
	t.Logf("actual admission/promotion/immediate removal gen2→3 (known %d bytes retained, rekey pending): HEAD=%d POST=%d blobPUT=%d manifestPUT=%d GET manifest=%d blob=%d", len(a.first.data), c.heads, c.posts, c.blobPuts, c.manifestPuts, m, n)
}
func checkActualImmediateRemoval(t *testing.T, a *authoredAdmissionFixture, got *nexttrust.CandidateAuthoredRemovalObservation, err error) {
	t.Helper()
	if err != nil || got == nil || got.OldGeneration != 2 || got.NewGeneration != 3 || !got.RekeyPending || !got.RemovedRosterSeatDenied || !got.RemovedLeafDenied || !got.OldSnapshotDenied || !got.OldCoverageDenied || !got.OldHistoryIndexDenied {
		t.Fatal(got, err)
	}
	digest := nextwire.Digest(sha256.Sum256(a.first.data))
	if got.OldMaterial.Version != a.first.creation.Version || got.RetainedMaterial.Version != a.first.creation.Version || got.OldMaterial.Digest != digest || got.RetainedMaterial.Digest != digest {
		t.Fatal(got)
	}
}
func TestCandidateActualRemovalRequiresCurrentExactApproval(t *testing.T) {
	t.Parallel()
	f := buildActualRemovalAuthor(t)
	a := f.promotion.admission
	ctx := t.Context()
	bad := f.request
	bad.ExpectedApproval = f.prior.OldApproval
	if got, err := nextrepo.PrepareCandidateReaderRemoval(ctx, f.source, &bad, a.first.device.signer, a.first.budget); got != nil || !errors.Is(err, artifact.ErrAuthority) {
		t.Fatal(got, err)
	}
	bad = f.request
	bad.Participant = a.first.device.id
	if got, err := nextrepo.PrepareCandidateReaderRemoval(ctx, f.source, &bad, a.first.device.signer, a.first.budget); got != nil || !errors.Is(err, artifact.ErrAuthority) {
		t.Fatal(got, err)
	}
	if got, err := nextrepo.PrepareCandidateReaderRemoval(ctx, f.source, &f.request, a.participant.signer, a.first.budget); got != nil || !errors.Is(err, artifact.ErrAuthority) {
		t.Fatal(got, err)
	}
}
