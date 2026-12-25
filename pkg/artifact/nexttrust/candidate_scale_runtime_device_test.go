package nexttrust_test

import (
	"bytes"
	"context"
	"errors"
	"maps"
	"testing"

	agefile "filippo.io/age"
	"github.com/enbu-net/enbu/pkg/artifact/nextfixtureoci"
	"github.com/enbu-net/enbu/pkg/artifact/nextissuancelocal"
	"github.com/enbu-net/enbu/pkg/artifact/nextpinlocal"
	"github.com/enbu-net/enbu/pkg/artifact/nexttrust"
)

func TestCandidateRuntimeDerivesDeviceAdmissionAndResume(t *testing.T) {
	t.Parallel()
	checkCandidateRuntimeReviewedDevice(t, false)
}
func checkCandidateRuntimeReviewedDevice(t *testing.T, afterPin bool) {
	t.Helper()
	ctx := t.Context()
	x := buildActualScaleOutboxFixture(t)
	first, retained, prepared := x.prepare(t)
	dir := t.TempDir()
	store, err := nextpinlocal.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = store.Commit(ctx, x.genesis, 0); err != nil {
		t.Fatal(err)
	}
	svc, err := nextissuancelocal.NewMembership(store, x.host, testControlRepo, testDataRepo, x.bindings, *x.budget)
	if err != nil {
		t.Fatal(err)
	}
	initial := &x.f.input.Initial
	firstReq := &nextissuancelocal.ScaleAdmissionContext{Initial: initial, Prior: x.authority, Admission: x.input, PriorRoutes: []nexttrust.CandidateDeltaControlBinding{{Full: initial.Anchor, Owned: initial.Anchor}}, Retained: retained, MaxRoutes: len(retained)}
	result, err := svc.BeginScaleAdmission(ctx, prepared, firstReq, x.f.budget.Fixture, 1)
	if err != nil {
		t.Fatal(err)
	}
	prior, err := result.Receipt.ScaleAuthority()
	if err != nil {
		t.Fatal(err)
	}
	second := buildActualScaleSecondOutbox(t, x, first, retained, prior, true)
	m0, b0, o0 := x.r.counts()
	routes, err := nexttrust.DeriveCandidateScaleDevicePlanRoutes(ctx, second.delta, prior, second.plan, 8192)
	m1, b1, o1 := x.r.counts()
	if err != nil || !maps.Equal(routes, second.retained) || m1-m0 != 1 || b1-b0 != 0 || o1 != o0 {
		t.Fatal("derived actual prior descriptor map differs", len(routes), len(second.retained), m1-m0, b1-b0, err)
	}
	t.Logf("derived %d exact prior route hints from one manifest GET, no blob GET/global scan", len(routes))
	// Remove the exact current prior manifest; a cached logical owner
	// map must not stand in for actual physical descriptor evidence.
	enc, err := nexttrust.EncodeCandidateOCIFixtureRoot(&first.Bundles[0], &first.Cut.Anchor, second.budget.Roots)
	if err != nil {
		t.Fatal(err)
	}
	path := "/v2/" + testControlRepo + "/manifests/" + enc.Manifest.Digest.String()
	x.r.mu.Lock()
	saved, ok := x.r.responses[path]
	delete(x.r.responses, path)
	x.r.mu.Unlock()
	if !ok {
		t.Fatal("expected prior fixture manifest")
	}
	if got, err := nexttrust.DeriveCandidateScaleDevicePlanRoutes(ctx, second.delta, prior, second.plan, 8192); got != nil || err == nil {
		t.Fatal("missing exact prior manifest accepted")
	}
	x.r.mu.Lock()
	x.r.responses[path] = saved
	x.r.mu.Unlock()
	// Only the prior context and actual new Join locator are used;
	// discard the helper's independently authored second plan and
	// explicit new retained map. Runtime derives its own fresh plan.
	second.prepared = nil
	second.plan = nil
	second.retained = nil
	second.delta = nil
	svc, err = nextissuancelocal.NewMembership(store, x.host, testControlRepo, testDataRepo, second.base, *second.budget)
	if err != nil {
		t.Fatal(err)
	}
	access := &nextissuancelocal.ScaleWorkspaceAccess{Initial: initial, Prior: prior, PriorRoutes: second.routes, MaxRoutes: len(retained)}
	identity := func(context.Context) (*agefile.HybridIdentity, error) { return initial.Identity, nil }
	runtime, err := nextissuancelocal.NewScaleStatusSession(svc, access, x.f.budget.Fixture, identity)
	if err != nil {
		t.Fatal(err)
	}
	if selected, err := runtime.SelectExistingDevice(ctx, initial.Device); selected != nil || err == nil {
		t.Fatal("authority-person unsupported selection accepted")
	}
	selected, err := runtime.SelectExistingDevice(ctx, x.input.Approval.ExpectedDevice)
	if err != nil || selected == nil || selected.Person != x.input.Person || selected.Slot != x.input.Slot || selected.Device != x.input.Approval.ExpectedDevice {
		t.Fatal(selected, err)
	}
	intent := nexttrust.NewCandidateScaleDeviceAdmissionInput(&second.input.Approval, *selected, nil)
	review, err := runtime.ReviewJoin(ctx, &second.input.Approval.Join)
	if err != nil || review == nil || review.Device != second.input.Approval.ExpectedDevice || review.ComparisonNonce != second.input.Approval.ExpectedNonce || review.DisplayName != "second actual reader" {
		t.Fatal("actual Join display mismatch", err)
	}
	if v, err := runtime.ReviewJoin(ctx, &x.input.Approval.Join); v != nil || err == nil {
		t.Fatal("already admitted prior device reviewed")
	}
	wrongLoc := second.input.Approval.Join
	wrongLoc.Owner.Object[0] ^= 1
	if v, err := runtime.ReviewJoin(ctx, &wrongLoc); v != nil || err == nil {
		t.Fatal("wrong exact Join locator reviewed")
	}
	_, otherIdentity := fixtureDeviceSeed(t, 243)
	wrongRuntime, err := nextissuancelocal.NewScaleStatusSession(svc, access, x.f.budget.Fixture, func(context.Context) (*agefile.HybridIdentity, error) { return otherIdentity.Identity, nil })
	if err != nil {
		t.Fatal(err)
	}
	if v, err := wrongRuntime.ReviewJoin(ctx, &second.input.Approval.Join); v != nil || err == nil {
		t.Fatal("wrong authority identity displayed name")
	}
	reviewed := &nextissuancelocal.ReviewedScaleDeviceIntent{Review: review.Handle, Selection: selected, ComparedNonce: second.input.Approval.ExpectedNonce, DisplayName: review.DisplayName}
	wrongReviewed := *reviewed
	wrongReviewed.ComparedNonce[0] ^= 1
	beforeReview := x.r.publicationCounts()
	if p, err := runtime.PrepareReviewedDeviceAdmission(ctx, &wrongReviewed, x.f.device.signer, x.f.budget, 8192, 16<<20); p != nil || err == nil {
		t.Fatal("unmatched human comparison accepted")
	}
	if x.r.publicationCounts() != beforeReview {
		t.Fatal("review or wrong comparison wrote")
	}
	if _, err := store.ReadIssuance(ctx); !errors.Is(err, nextpinlocal.ErrNoCandidateIssuance) {
		t.Fatal("review staged authorization")
	}

	bad := *intent
	bad.Admission.Slot++
	if p, err := runtime.PrepareDeviceAdmission(ctx, &bad, x.f.device.signer, x.f.budget, 8192, 16<<20); p != nil || err == nil {
		t.Fatal("separate slot differs but accepted")
	}
	if p, err := runtime.PrepareDeviceAdmission(ctx, intent, x.f.device.signer, x.f.budget, 0, 16<<20); p != nil || err == nil {
		t.Fatal("derived route bound ignored")
	}
	plan, err := runtime.PrepareReviewedDeviceAdmission(ctx, reviewed, x.f.device.signer, x.f.budget, 8192, 16<<20)
	if err != nil {
		t.Fatal(err)
	}
	before := x.r.publicationCounts()
	x.r.mu.Lock()
	x.r.dropNextBlob = true
	x.r.mu.Unlock()
	if v, err := runtime.BeginDeviceAdmission(ctx, plan, 8192, 2); v != nil || err == nil {
		t.Fatal("expected interrupted upload", v, err)
	}
	after := x.r.publicationCounts()
	if after.posts <= before.posts || after.blobPuts <= before.blobPuts {
		t.Fatal("no actual attempted upload")
	}
	pending, err := store.ReadIssuance(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(pending.Wire(), []byte(review.DisplayName)) {
		t.Fatal("pending contains plain review label")
	}
	_, next := pending.Positions()
	if err = store.Close(); err != nil {
		t.Fatal(err)
	}
	store, err = nextpinlocal.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = store.Close() }()
	// Reconstruct actual prior with original approval, never deserialize
	// a trust receipt or ask the caller for the new retained owner map.
	gen, err := nexttrust.VerifyCandidateScaleGenesisAuthority(ctx, x.source, initial, &x.f.input.InitialCoverage, x.f.budget.Fixture)
	if err != nil {
		t.Fatal(err)
	}
	source, err := nextfixtureoci.NewLocalReader(x.host, testControlRepo, testDataRepo, second.base, second.budget.Roots)
	if err != nil {
		t.Fatal(err)
	}
	delta, err := nexttrust.NewCandidateDeltaFixtureReader(source, second.routes, len(retained))
	if err != nil {
		t.Fatal(err)
	}
	_, prior, err = nexttrust.VerifyCandidatePublishedScaleAdmission(ctx, delta, initial, gen, x.input, &first.Cut, x.f.budget.Fixture)
	if err != nil {
		t.Fatal(err)
	}
	access.Prior = prior
	corrupt, err := nexttrust.CandidatePendingWithoutHistoryForTest(pending)
	if err != nil {
		t.Fatal("synthetic checksum-valid missing history fixture", err)
	}
	if err = nexttrust.CheckCandidateScaleDevicePendingHeader(ctx, delta, initial, prior, corrupt, x.f.budget.Fixture); err == nil {
		t.Fatal("checksum valid missing signed top-level object accepted")
	}
	expectedGeneration := uint64(2)
	if afterPin {
		simulateReviewedAfterPin(t, x, second, store, delta, initial, prior, intent, pending, len(retained))
		expectedGeneration = 3
	}
	svc, err = nextissuancelocal.NewMembership(store, x.host, testControlRepo, testDataRepo, second.base, *second.budget)
	if err != nil {
		t.Fatal(err)
	}
	runtime, err = nextissuancelocal.NewScaleStatusSession(svc, access, x.f.budget.Fixture, identity)
	if err != nil {
		t.Fatal(err)
	}
	clean := *initial
	clean.Identity = nil
	witness := &nextissuancelocal.ScaleBootstrapWitness{Initial: clean, Coverage: x.f.input.InitialCoverage, Steps: []nextissuancelocal.ScaleBootstrapStep{{Cut: first.Cut, Admission: x.input}}, KnownJoins: []nexttrust.CandidateFixtureLocator{second.input.Approval.Join}, MaxRoutes: 8192, MaxRetained: 8192}
	manualRecovery, err := runtime.ApprovalRecovery(ctx)
	if err != nil {
		t.Fatal("manual prior runtime recovery failed", err)
	}
	preRebuild := x.r.publicationCounts()
	runtime, err = svc.ReconstructScaleStatusSession(ctx, witness, x.f.budget.Fixture, identity)
	if err != nil || x.r.publicationCounts() != preRebuild {
		t.Fatal("cold pending prior rebuild", err)
	}
	coldRecovery, err := runtime.ApprovalRecovery(ctx)
	if err != nil || *coldRecovery != *manualRecovery || x.r.publicationCounts() != preRebuild {
		t.Fatal("cold/manual recovery differ", coldRecovery, manualRecovery, err)
	}
	bad = *intent
	bad.Existing.Approval[0] ^= 1
	before = x.r.publicationCounts()
	if v, err := runtime.ResumeDeviceAdmission(ctx, &bad, 8192, expectedGeneration); v != nil || !errors.Is(err, nexttrust.ErrCandidateIssuanceConflict) {
		t.Fatal("wrong selection accepted", v, err)
	}
	if x.r.publicationCounts() != before {
		t.Fatal("wrong selected approval wrote")
	}
	recovery, err := runtime.ApprovalRecovery(ctx)
	phase := nextissuancelocal.ScaleApprovalPendingReview
	if afterPin {
		phase = nextissuancelocal.ScaleApprovalPendingCleanupReview
	}
	if err != nil || recovery.Phase != phase || recovery.LocalGeneration != expectedGeneration || x.r.publicationCounts() != before {
		t.Fatal("invalid recovery phase observation", recovery, err)
	}
	freshReview, err := runtime.ReviewPendingJoin(ctx, &second.input.Approval.Join)
	if err != nil || freshReview == nil || freshReview.ComparisonNonce != reviewed.ComparedNonce {
		t.Fatal("fresh pending review mismatch", err)
	}
	reviewed.Review = freshReview.Handle
	wrongReviewed = *reviewed
	wrongReviewed.ComparedNonce[0] ^= 1
	if v, err := runtime.ResumeReviewedDeviceAdmission(ctx, &wrongReviewed, 8192, expectedGeneration); v != nil || err == nil {
		t.Fatal("wrong pending comparison accepted")
	}
	if x.r.publicationCounts() != before {
		t.Fatal("wrong pending review wrote")
	}
	out, err := runtime.ResumeReviewedDeviceAdmission(ctx, reviewed, 8192, expectedGeneration)
	if afterPin && x.r.publicationCounts() != before {
		t.Fatal("after-pin cleanup caused remote writes")
	}
	if err != nil || out.Pin.Value != next || out.Pin.LocalGeneration != 3 {
		t.Fatal(out, err)
	}
	status, err := out.Next.Status(ctx)
	if err != nil || status.Verified.Pin != out.Pin.Value || status.LocalGeneration != 3 || status.Verified.KeyGeneration != 3 || len(status.Verified.Live) != 1 {
		t.Fatal(status, err)
	}
	if v, err := out.Next.ReviewJoin(ctx, &second.input.Approval.Join); v != nil || err == nil {
		t.Fatal("already admitted device reviewed again")
	}
	if v, err := out.Next.PrepareReviewedDeviceAdmission(ctx, reviewed, x.f.device.signer, x.f.budget, 8192, 16<<20); v != nil || err == nil {
		t.Fatal("stale prior review accepted")
	}
	if v, err := runtime.Status(ctx); v != nil || !errors.Is(err, nexttrust.ErrCandidatePinLink) {
		t.Fatal("old runtime silently advanced", v, err)
	}
	if _, err = store.ReadIssuance(ctx); !errors.Is(err, nextpinlocal.ErrNoCandidateIssuance) {
		t.Fatal(err)
	}
	t.Logf("actual signed Join review + explicit comparison, internally derived exact prior routes, interrupted upload and fresh pending resume (after-pin=%t) without caller retained map", afterPin)
}
