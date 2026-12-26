package nexttrust_test

import (
	"bytes"
	"context"
	"crypto/sha512"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"

	agefile "filippo.io/age"
	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/nextfixtureoci"
	"github.com/enbu-net/enbu/pkg/artifact/nextissuancelocal"
	"github.com/enbu-net/enbu/pkg/artifact/nextpinlocal"
	"github.com/enbu-net/enbu/pkg/artifact/nexttrust"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
)

func routedCandidateService(t *testing.T, f *signedLocalCheckpointFixture, store *nextpinlocal.EncryptedAuthorityCheckpointStore, expected *nexttrust.CandidatePinState, known []nexttrust.CandidateOCIRootBinding, b *nextfixtureoci.LocalFixturePublicationBudget, provider *signedServiceTestProvider) (*nextissuancelocal.ScaleStatusSession, error) {
	t.Helper()
	access := f.access
	access.Identity = nil
	return nextissuancelocal.NewRoutedMembership(t.Context(), store, f.x.host, testControlRepo, testDataRepo, *b, &nextissuancelocal.RoutedMembershipAccess{Expected: expected, Access: access, Card: f.x.f.device.wire, KnownJoins: known}, f.x.f.budget.Fixture, func(context.Context) (*agefile.HybridIdentity, error) { return f.access.Identity, nil }, provider.get)
}
func TestCandidateRoutedMembershipServiceActualFreshPartialAndAlreadyNext(t *testing.T) {
	t.Parallel()
	f := buildSignedLocalCheckpointFixture(t)
	x := f.x
	ctx := t.Context()
	card := x.f.device.wire
	dir := t.TempDir()
	store := prepareRoutedActualStorePrior(t, f, dir)
	second := buildActualScaleSecondOutbox(t, x, f.first, f.retained, f.authority, true)
	var join nexttrust.CandidateOCIRootBinding
	for i := range second.base {
		if second.base[i].Locator == second.deviceInput.Admission.Approval.Join {
			join = second.base[i]
			break
		}
	}
	known := []nexttrust.CandidateOCIRootBinding{join}
	f.retireOld(t)
	provider := &signedServiceTestProvider{key: x.f.device.signer}
	before := x.r.publicationCounts()
	checkRoutedConstructorRefusals(t, f, store, known, second.budget, provider)
	session, err := routedCandidateService(t, f, store, &f.state, known, second.budget, provider)
	if err != nil {
		t.Fatal(err)
	}
	phase, err := session.ApprovalRecovery(ctx)
	if err != nil || phase.Phase != nextissuancelocal.ScaleApprovalReady || phase.LocalGeneration != 2 {
		t.Fatal(phase, err)
	}
	reviewed := routedReviewedIntent(t, session, &join.Locator, x.input.Approval.ExpectedDevice, second.deviceInput.Admission.Approval.ExpectedNonce, false)
	wrong := *reviewed
	wrong.ComparedNonce[0] ^= 1
	if got, e := session.PrepareReviewedDeviceAdmission(ctx, &wrong, x.f.device.signer, x.f.budget, 8192, 16<<20); got != nil || e == nil {
		t.Fatal("wrong explicit comparison accepted", got, e)
	}
	wrongSelection := *reviewed
	modified := *reviewed.Selection
	modified.Approval[0] ^= 1
	wrongSelection.Selection = &modified
	if got, e := session.PrepareReviewedDeviceAdmission(ctx, &wrongSelection, x.f.device.signer, x.f.budget, 8192, 16<<20); got != nil || e == nil {
		t.Fatal("wrong explicit selection accepted", got, e)
	}
	prepared, err := session.PrepareReviewedDeviceAdmission(ctx, reviewed, x.f.device.signer, x.f.budget, 8192, 16<<20)
	if err != nil {
		t.Fatal(err)
	}
	if x.r.publicationCounts() != before || provider.calls != 0 {
		t.Fatal("open/review/prepare wrote or acquired completion signer")
	}
	x.r.mu.Lock()
	x.r.dropNextBlob = true
	x.r.mu.Unlock()
	if got, e := session.BeginDeviceAdmission(ctx, prepared, 8192, 2); got != nil || e == nil {
		t.Fatal("partial service result accepted", got, e)
	}
	partial := x.r.publicationCounts()
	if provider.calls != 0 {
		t.Fatal("incomplete actual publication acquired signer")
	}
	if got, e := store.Read(ctx, card, &f.state); got == nil || e != nil {
		t.Fatal(got, e)
	}
	pending, err := store.ReadIssuance(ctx)
	if err != nil {
		t.Fatal(err)
	}
	pendingWire := pending.Wire()
	if err = store.Close(); err != nil {
		t.Fatal(err)
	}
	fresh, err := nextpinlocal.OpenEncryptedAuthorityCheckpoint(dir)
	if err != nil {
		t.Fatal(err)
	}
	// Fresh service sees only the actual durable prior, its compact known
	// resolver, independently supplied own identity and explicit Join.
	retry, err := routedCandidateService(t, f, fresh, &f.state, known, second.budget, provider)
	if err != nil {
		t.Fatal(err)
	}
	phase, err = retry.ApprovalRecovery(ctx)
	if err != nil || phase.Phase != nextissuancelocal.ScaleApprovalPendingReview || phase.LocalGeneration != 2 {
		t.Fatal(phase, err)
	}
	if x.r.publicationCounts() != partial || provider.calls != 0 {
		t.Fatal("pending review performed unauthorized writes")
	}
	// Explicit prior selection is rechecked, not inherited as permission.
	reviewed = routedReviewedIntent(t, retry, &join.Locator, x.input.Approval.ExpectedDevice, second.deviceInput.Admission.Approval.ExpectedNonce, true)
	wrong = *reviewed
	wrong.ComparedNonce[0] ^= 1
	if got, e := retry.ResumeReviewedDeviceAdmission(ctx, &wrong, 8192, 2); got != nil || e == nil || provider.calls != 0 || x.r.publicationCounts() != partial {
		t.Fatal("wrong fresh comparison changed pending", got, e)
	}
	wrongSelection = *reviewed
	modified = *reviewed.Selection
	modified.Approval[0] ^= 1
	wrongSelection.Selection = &modified
	if got, e := retry.ResumeReviewedDeviceAdmission(ctx, &wrongSelection, 8192, 2); got != nil || e == nil || provider.calls != 0 || x.r.publicationCounts() != partial {
		t.Fatal("wrong fresh selection changed pending", got, e)
	}
	completed, err := retry.ResumeReviewedDeviceAdmission(ctx, reviewed, 8192, 2)
	if err != nil || completed.Pin.LocalGeneration != 3 || completed.Pin.Value.Sequence != 2 || provider.calls != 1 || provider.closes != 1 {
		t.Fatal(completed, err, provider.calls, provider.closes)
	}
	finalWrites := x.r.publicationCounts()
	if got, e := fresh.ReadIssuance(ctx); got != nil || !errors.Is(e, nextpinlocal.ErrNoCandidateIssuance) {
		t.Fatal(got, e)
	}
	state := *completed.Pin
	// The new in-process service uses compact current-only retained
	// hints too; it need not reconstruct the previous full recipe.
	currentStatus, err := completed.Next.Status(ctx)
	if err != nil || currentStatus.Verified.Pin != state.Value || currentStatus.LocalGeneration != 3 || currentStatus.Verified.KeyGeneration != 3 || len(currentStatus.Verified.Live) != 1 {
		t.Fatal(currentStatus, err)
	}
	currentView, err := completed.Next.PinnedCheckpoint(ctx, &x.f.creation.Version)
	if err != nil || currentView.Material == nil || currentView.Material.Digest != artifact.Digest(sha512.Sum384(x.f.data)) {
		t.Fatal(currentView, err)
	}
	if x.r.publicationCounts() != finalWrites || provider.calls != 1 {
		t.Fatal("new compact session wrote/acquired signer")
	}
	stateRecord, err := fresh.Read(ctx, card, &state)
	if err != nil {
		t.Fatal(err)
	}
	stateWire, err := stateRecord.Wire()
	if err != nil {
		t.Fatal(err)
	}
	checkRoutedServiceAlreadyNext(t, f, fresh, retry, reviewed, known, second.budget, provider, &state, stateWire, pendingWire, dir)
	if x.r.publicationCounts() != finalWrites {
		t.Fatal("already-next cleanup republished")
	}
	if err = fresh.Close(); err != nil {
		t.Fatal(err)
	}
	// A fresh ready service after the exact pending was cleaned can
	// reconstruct the current state and select actual material without
	// predecessor Snapshot/Coverage or answered Join.
	bindings := second.base
	// The former first-cut data roots and this answered Join are known
	// independently in the test; the new actual plan was not retained as
	// a caller recipe. They may be removed after cleanup only.
	removeRoutedOldData(t, f, bindings, f.first.Cut, join.Locator)
	again, err := nextpinlocal.OpenEncryptedAuthorityCheckpoint(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = again.Close() }()
	final, err := routedCandidateService(t, f, again, &state, nil, second.budget, provider)
	if err != nil {
		t.Fatal(err)
	}
	status, err := final.Status(ctx)
	if err != nil || status.LocalGeneration != 3 || status.Verified.Pin != state.Value || status.Verified.KeyGeneration != 3 || len(status.Verified.Live) != 1 {
		t.Fatal(status, err)
	}
	view, err := final.PinnedCheckpoint(ctx, &x.f.creation.Version)
	if err != nil || view.Material == nil || view.Material.Digest != artifact.Digest(sha512.Sum384(x.f.data)) || view.Material.FetchedChunks != 2 {
		t.Fatal(view, err)
	}
	if x.r.publicationCounts() != finalWrites || provider.calls != 1 {
		t.Fatal("fresh ready service wrote or acquired signer")
	}
	t.Logf("routed service real partial HEAD/POST/blobPUT/manifestPUT=%d/%d/%d/%d, fresh exact retry=%d/%d/%d/%d, already-next and post-GC status no writes", partial.heads-before.heads, partial.posts-before.posts, partial.blobPuts-before.blobPuts, partial.manifestPuts-before.manifestPuts, finalWrites.heads-partial.heads, finalWrites.posts-partial.posts, finalWrites.blobPuts-partial.blobPuts, finalWrites.manifestPuts-partial.manifestPuts)
}
func checkRoutedServiceAlreadyNext(t *testing.T, f *signedLocalCheckpointFixture, store *nextpinlocal.EncryptedAuthorityCheckpointStore, old *nextissuancelocal.ScaleStatusSession, reviewed *nextissuancelocal.ReviewedScaleDeviceIntent, known []nexttrust.CandidateOCIRootBinding, b *nextfixtureoci.LocalFixturePublicationBudget, provider *signedServiceTestProvider, state *nexttrust.CandidatePinState, stateWire, pendingWire []byte, dir string) {
	t.Helper()
	x := f.x
	ctx := t.Context()
	card := x.f.device.wire
	// Simulate the exact pending bytes surviving interrupted cleanup after
	// actual verified pin replacement. Lower store tests exercise real
	// child-process interrupts; this service test exercises the retry.
	// The directory is supplied by the test, not a production pin path.
	path := filepath.Join(dir, "next-candidate-issuance.cbor")
	if err := os.WriteFile(path, pendingWire, 0o600); err != nil {
		t.Fatal(err)
	}
	before := x.r.publicationCounts()
	am0, ab0, ao0 := x.r.counts()
	probe, err := nextpinlocal.OpenEncryptedAuthorityCheckpoint(dir)
	if err != nil {
		t.Fatal(err)
	}
	if got, e := routedCandidateService(t, f, probe, state, known, b, provider); got != nil || !errors.Is(e, nextissuancelocal.ErrRoutedPriorUnavailable) {
		t.Fatal("fresh already-next fabricated prior proof", got, e)
	}
	if got, e := probe.ReadIssuance(ctx); e != nil || !slices.Equal(got.Wire(), pendingWire) {
		t.Fatal(got, e)
	}
	local, err := probe.Read(ctx, card, state)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := local.Wire()
	if err != nil || !bytes.Equal(raw, stateWire) {
		t.Fatal(err)
	}
	am1, ab1, ao1 := x.r.counts()
	if x.r.publicationCounts() != before || provider.calls != 1 || am1 != am0 || ab1 != ab0 || ao1 != ao0 {
		t.Fatal("refused fresh cleanup contacted provider or changed state")
	}
	if err = probe.Close(); err != nil {
		t.Fatal(err)
	}
	// The same existing session still possesses the exact previously
	// checked prior, and its old roots have not been retired. No new
	// signer may be required for independent readback and exact cleanup.
	provider.deny = true
	again := routedReviewedIntent(t, old, &known[0].Locator, reviewed.Selection.Device, reviewed.ComparedNonce, true)
	cleanup, err := old.ResumeReviewedDeviceAdmission(ctx, again, 8192, state.LocalGeneration)
	if err != nil || *cleanup.Pin != *state || provider.calls != 1 || provider.closes != 1 {
		t.Fatal(cleanup, err, provider.calls, provider.closes)
	}
	if got, e := store.ReadIssuance(ctx); got != nil || !errors.Is(e, nextpinlocal.ErrNoCandidateIssuance) {
		t.Fatal(got, e)
	}
	if x.r.publicationCounts() != before {
		t.Fatal("already-next retry wrote provider")
	}
}

func routedReviewedIntent(t *testing.T, session *nextissuancelocal.ScaleStatusSession, join *nexttrust.CandidateFixtureLocator, device nextwire.DeviceID, nonce artifact.ID, pending bool) *nextissuancelocal.ReviewedScaleDeviceIntent {
	t.Helper()
	ctx := t.Context()
	reviewFn := session.ReviewJoin
	selectFn := session.SelectExistingDevice
	if pending {
		reviewFn = session.ReviewPendingJoin
		selectFn = session.SelectPendingExistingDevice
	}
	review, err := reviewFn(ctx, join)
	if err != nil || review.ComparisonNonce != nonce {
		t.Fatal(review, err)
	}
	selection, err := selectFn(ctx, device)
	if err != nil {
		t.Fatal(err)
	}
	return &nextissuancelocal.ReviewedScaleDeviceIntent{Review: review.Handle, Selection: selection, ComparedNonce: nonce, DisplayName: review.DisplayName}
}

func checkRoutedConstructorRefusals(t *testing.T, f *signedLocalCheckpointFixture, store *nextpinlocal.EncryptedAuthorityCheckpointStore, known []nexttrust.CandidateOCIRootBinding, b *nextfixtureoci.LocalFixturePublicationBudget, provider *signedServiceTestProvider) {
	t.Helper()
	x := f.x
	ctx := t.Context()
	before := x.r.publicationCounts()
	stale := f.state
	stale.LocalGeneration++
	if got, err := routedCandidateService(t, f, store, &stale, known, b, provider); got != nil || err == nil {
		t.Fatal("wrong intact pin accepted", got, err)
	}
	bad := slices.Clone(known)
	bad[0].Manifest[0] ^= 1
	if got, err := routedCandidateService(t, f, store, &f.state, bad, b, provider); got != nil || err == nil {
		t.Fatal("incorrect known Join locator", got, err)
	}
	access := f.access
	access.Identity = nil
	device, pair := fixtureDeviceSeed(t, 239)
	request := &nextissuancelocal.RoutedMembershipAccess{Expected: &f.state, Access: access, Card: device.wire, KnownJoins: known}
	ident := func(context.Context) (*agefile.HybridIdentity, error) { return f.access.Identity, nil }
	if got, err := nextissuancelocal.NewRoutedMembership(ctx, store, x.host, testControlRepo, testDataRepo, *b, request, x.f.budget.Fixture, ident, provider.get); got != nil || err == nil {
		t.Fatal("wrong known actual card", got, err)
	}
	request.Card = x.f.device.wire
	wrong := func(context.Context) (*agefile.HybridIdentity, error) { return pair.Identity, nil }
	if got, err := nextissuancelocal.NewRoutedMembership(ctx, store, x.host, testControlRepo, testDataRepo, *b, request, x.f.budget.Fixture, wrong, provider.get); got != nil || err == nil {
		t.Fatal("wrong actual recipient identity", got, err)
	}
	if x.r.publicationCounts() != before || provider.calls != 0 {
		t.Fatal("refused constructor wrote/acquired signer")
	}
	if got, err := store.Read(ctx, x.f.device.wire, &f.state); got == nil || err != nil {
		t.Fatal(got, err)
	}
	if got, err := store.ReadIssuance(ctx); got != nil || !errors.Is(err, nextpinlocal.ErrNoCandidateIssuance) {
		t.Fatal(got, err)
	}
}
