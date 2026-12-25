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

type actualPromotionFixture struct {
	admission *authoredAdmissionFixture
	prior     *nexttrust.CandidateReaderAdmissionPlan
	request   nexttrust.CandidateWriterPromotionInput
	bundles   []nexttrust.CandidateFixtureBundle
	source    *nexttrust.CandidateFixtureReader
}

func buildActualPromotion(t *testing.T, blob bool) *actualPromotionFixture {
	t.Helper()
	f := buildAuthoredAdmission(t, blob)
	ctx := t.Context()
	prior, err := nextrepo.PrepareCandidateReaderAdmission(ctx, f.source, &f.request, f.first.device.signer, f.first.budget)
	if err != nil {
		t.Fatal(err)
	}
	f.input.Cut = prior.Cut
	bundles := append(append([]nexttrust.CandidateFixtureBundle{}, f.bundles...), prior.Bundles...)
	source, _, err := nexttrust.BuildCandidateFixtureReader(bundles, nexttrust.CandidateFixtureReaderBudget{MaxRoots: 10, MaxObjects: 128, MaxBytes: 64 << 20})
	if err != nil {
		t.Fatal(err)
	}
	obs, err := nexttrust.CheckCandidateAuthoredAdmission(ctx, source, &f.input, f.first.budget.Fixture)
	checkActualAuthoredAdmission(t, f, obs, err)
	req := nexttrust.CandidateWriterPromotionInput{Admission: f.request, Previous: prior.Cut, Participant: f.join.Device, ExpectedApproval: obs.ParticipantApproval}
	return &actualPromotionFixture{admission: f, prior: prior, request: req, bundles: bundles, source: source}
}
func TestCandidateActualWriterOnlyPromotionLocalOCI(t *testing.T) {
	t.Parallel()
	f := buildActualPromotion(t, true)
	a := f.admission
	ctx := t.Context()
	plan, err := nextrepo.PrepareCandidateWriterPromotion(ctx, f.source, &f.request, a.first.device.signer, a.first.budget)
	if err != nil {
		t.Fatal(err)
	}
	if plan.Generation != 2 || plan.Participant != a.join.Device || plan.OldApproval != f.request.ExpectedApproval || plan.NewApproval == plan.OldApproval {
		t.Fatal("wrong writer approval")
	}
	old, newObjects := f.prior.Bundles[1].Objects, plan.Bundles[1].Objects
	if len(old) != len(newObjects) {
		t.Fatal(len(old), len(newObjects))
	}
	for i := 1; i < len(old); i++ {
		if !bytes.Equal(old[i], newObjects[i]) {
			t.Fatal("history/material changed", i)
		}
	}
	in := &nexttrust.CandidateAuthoredPromotionInput{Request: f.request, Cut: plan.Cut, ParticipantIdentity: a.input.ParticipantIdentity}
	all := append(append([]nexttrust.CandidateFixtureBundle{}, f.bundles...), plan.Bundles...)
	source, locs, err := nexttrust.BuildCandidateFixtureReader(all, nexttrust.CandidateFixtureReaderBudget{MaxRoots: 13, MaxObjects: 128, MaxBytes: 64 << 20})
	if err != nil {
		t.Fatal(err)
	}
	got, err := nexttrust.CheckCandidateAuthoredPromotion(ctx, source, in, a.first.budget.Fixture)
	checkActualPromotion(t, f, plan, got, err)
	r := newPublishingRegistry()
	pub, host := useFixturePublisher(t, r)
	pb := publicationBudget(13, nextfixtureoci.ReuseUploadedBlobInOperation)
	base, err := pub.Publish(ctx, all[:7], locs[:7], pb)
	if err != nil {
		t.Fatal(err)
	}
	prior, err := pub.Publish(ctx, []nexttrust.CandidateFixtureBundle{all[8], all[9], all[7]}, []nexttrust.CandidateFixtureLocator{locs[8], locs[9], locs[7]}, pb)
	if err != nil {
		t.Fatal(err)
	}
	next, err := pub.Publish(ctx, []nexttrust.CandidateFixtureBundle{all[11], all[12], all[10]}, []nexttrust.CandidateFixtureLocator{locs[11], locs[12], locs[10]}, pb)
	if err != nil {
		t.Fatal(err)
	}
	bind := append(append(base.Bindings, prior.Bindings...), next.Bindings...)
	reader, err := nextfixtureoci.NewLocalReader(host, testControlRepo, testDataRepo, bind, pb.Roots)
	if err != nil {
		t.Fatal(err)
	}
	got, err = nexttrust.CheckCandidateAuthoredPromotion(ctx, reader, in, a.first.budget.Fixture)
	checkActualPromotion(t, f, plan, got, err)
	m, n, other := r.counts()
	if other != 0 {
		t.Fatal(other)
	}
	c := r.publicationCounts()
	t.Logf("actual reader admission followed by generation2 writer-only promotion of %d bytes: HEAD=%d POST=%d blobPUT=%d manifestPUT=%d GET manifest=%d blob=%d", len(a.first.data), c.heads, c.posts, c.blobPuts, c.manifestPuts, m, n)
	cb := nexttrust.CandidateCreationBudget(a.first.budget)
	update, err := nexttrust.CandidatePromotedWriterUpdateForTest(ctx, reader, in, a.participant.signer, cb)
	if err != nil || update.Version.Artifact != a.first.creation.Version.Artifact || update.Version.Commit == a.first.creation.Version.Commit {
		t.Fatal(update, err)
	}
}
func checkActualPromotion(t *testing.T, f *actualPromotionFixture, plan *nexttrust.CandidateWriterPromotionPlan, got *nexttrust.CandidateAuthoredPromotionObservation, err error) {
	t.Helper()
	if err != nil || got == nil || !got.Writer || !got.HistoryCarried || got.OldApproval != plan.OldApproval || got.NewApproval != plan.NewApproval {
		t.Fatal(got, err)
	}
	a := got.Promotion
	if a == nil || a.OldGeneration != 2 || a.NewGeneration != 2 || a.KeySeparated || a.RootSecretChanged || a.CheckedSuccessor != plan.Cut.Anchor.Owner ||
		len(a.SelectedParticipantMaterial) != 1 || a.SelectedParticipantMaterial[0].Digest != nextwire.Digest(sha256.Sum256(f.admission.first.data)) || a.SelectedParticipantMaterial[0].Version != f.admission.first.creation.Version {
		t.Fatal(a)
	}
}
func TestCandidateWriterPromotionRequiresCurrentExplicitApproval(t *testing.T) {
	t.Parallel()
	f := buildActualPromotion(t, false)
	a := f.admission
	ctx := t.Context()
	bad := f.request
	bad.ExpectedApproval[0] ^= 1
	if got, err := nextrepo.PrepareCandidateWriterPromotion(ctx, f.source, &bad, a.first.device.signer, a.first.budget); got != nil || !errors.Is(err, artifact.ErrAuthority) {
		t.Fatal(got, err)
	}
	bad = f.request
	bad.Participant[0] ^= 1
	if got, err := nextrepo.PrepareCandidateWriterPromotion(ctx, f.source, &bad, a.first.device.signer, a.first.budget); got != nil || !errors.Is(err, artifact.ErrAuthority) {
		t.Fatal(got, err)
	}
	if got, err := nextrepo.PrepareCandidateWriterPromotion(ctx, f.source, &f.request, a.participant.signer, a.first.budget); got != nil || !errors.Is(err, artifact.ErrAuthority) {
		t.Fatal(got, err)
	}
}
