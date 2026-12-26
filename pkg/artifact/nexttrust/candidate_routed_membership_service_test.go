package nexttrust_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/sha512"
	"encoding/hex"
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
	pending, err := store.ReadIssuance(ctx, card)
	if err != nil {
		t.Fatal(err)
	}
	pendingWire := pending.Wire()
	wrapperWire, err := os.ReadFile(filepath.Join(dir, "next-candidate-issuance.cbor"))
	if err != nil {
		t.Fatal(err)
	}
	recovery, err := store.ReadRecovery(ctx, card)
	if err != nil {
		t.Fatal(err)
	}
	priorWire, err := recovery.Prior.Wire()
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(recovery.Pending.Wire(), pendingWire) || recovery.Digest != nexttrust.CandidateLocalDigest(sha512.Sum384(wrapperWire)) {
		t.Fatal("exact wrapper pending/digest")
	}
	t.Logf("actual routed wrapper %d bytes = exact pending %d + signed encrypted prior %d + framing %d", len(wrapperWire), len(pendingWire), len(priorWire), len(wrapperWire)-len(pendingWire)-len(priorWire))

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
	if got, e := fresh.ReadIssuance(ctx, card); got != nil || !errors.Is(e, nextpinlocal.ErrNoCandidateIssuance) {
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
	if err != nil || currentView.Material == nil || currentView.Material.Digest != nextwire.Digest(sha256.Sum256(x.f.data)) {
		t.Fatal(currentView, err)
	}
	if x.r.publicationCounts() != finalWrites || provider.calls != 1 {
		t.Fatal("new compact session wrote/acquired signer")
	}
	stateRecord, err := fresh.Read(ctx, card, &state)
	if err != nil {
		t.Fatal(err)
	}
	if digest, ok := stateRecord.OutboxDigest(); !ok || digest != nexttrust.CandidateLocalDigest(sha512.Sum384(wrapperWire)) {
		t.Fatal("current checkpoint not bound to exact original wrapper")
	}
	stateWire, err := stateRecord.Wire()
	if err != nil {
		t.Fatal(err)
	}
	checkRoutedServiceAlreadyNext(t, f, fresh, retry, reviewed, known, second.budget, provider, &state, stateWire, pendingWire, wrapperWire, dir)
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
	if err != nil || view.Material == nil || view.Material.Digest != nextwire.Digest(sha256.Sum256(x.f.data)) || view.Material.FetchedChunks != 2 {
		t.Fatal(view, err)
	}
	if x.r.publicationCounts() != finalWrites || provider.calls != 1 {
		t.Fatal("fresh ready service wrote or acquired signer")
	}
	t.Logf("routed service real partial HEAD/POST/blobPUT/manifestPUT=%d/%d/%d/%d, fresh exact retry=%d/%d/%d/%d, already-next and post-GC status no writes", partial.heads-before.heads, partial.posts-before.posts, partial.blobPuts-before.blobPuts, partial.manifestPuts-before.manifestPuts, finalWrites.heads-partial.heads, finalWrites.posts-partial.posts, finalWrites.blobPuts-partial.blobPuts, finalWrites.manifestPuts-partial.manifestPuts)
}
func checkRoutedServiceAlreadyNext(t *testing.T, f *signedLocalCheckpointFixture, store *nextpinlocal.EncryptedAuthorityCheckpointStore, old *nextissuancelocal.ScaleStatusSession, reviewed *nextissuancelocal.ReviewedScaleDeviceIntent, known []nexttrust.CandidateOCIRootBinding, b *nextfixtureoci.LocalFixturePublicationBudget, provider *signedServiceTestProvider, state *nexttrust.CandidatePinState, stateWire, pendingWire, wrapperWire []byte, dir string) {
	t.Helper()
	x := f.x
	ctx := t.Context()
	card := x.f.device.wire
	path := filepath.Join(dir, "next-candidate-issuance.cbor")
	// Simulate the exact surviving durable wrapper after an independently
	// checked replacement. A bare previous format must not auto-migrate.
	if err := os.WriteFile(path, pendingWire, 0o600); err != nil {
		t.Fatal(err)
	}
	before := x.r.publicationCounts()
	probe, err := nextpinlocal.OpenEncryptedAuthorityCheckpoint(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = probe.Close() }()
	if got, e := routedCandidateService(t, f, probe, state, known, b, provider); got != nil || e == nil {
		t.Fatal("bare old pending accepted", got, e)
	}
	assertRoutedServiceFiles(t, probe, card, state, stateWire, path, pendingWire)
	if err = os.WriteFile(path, wrapperWire, 0o600); err != nil {
		t.Fatal(err)
	}
	// Missing old prior data cannot be inferred from current signed
	// checkpoint/receipt. Keep the exact wrapper and state on refusal.
	for _, binding := range f.bindings {
		if binding.Locator != f.first.Cut.Snapshot {
			continue
		}
		oldPath := "/v2/" + fixtureOCIRepository(&binding.Locator) + "/manifests/sha256:" + hex.EncodeToString(binding.Manifest[:])
		x.r.mu.Lock()
		saved, ok := x.r.responses[oldPath]
		delete(x.r.responses, oldPath)
		x.r.mu.Unlock()
		if !ok {
			t.Fatal("missing predecessor fixture")
		}
		got, e := routedCandidateService(t, f, probe, state, known, b, provider)
		x.r.mu.Lock()
		x.r.responses[oldPath] = saved
		x.r.mu.Unlock()
		if got != nil || e == nil {
			t.Fatal("missing prior accepted", got, e)
		}
		assertRoutedServiceFiles(t, probe, card, state, stateWire, path, wrapperWire)
	}
	if x.r.publicationCounts() != before || provider.calls != 1 {
		t.Fatal("refused cleanup changed provider")
	}
	checkRoutedFreshCleanupIdentityRefusal(t, f, probe, state, known, b, provider)
	assertRoutedServiceFiles(t, probe, card, state, stateWire, path, wrapperWire)
	provider.deny = true
	got, err := routedCandidateService(t, f, probe, state, known, b, provider)
	if err != nil {
		t.Fatal(err)
	}
	phase, err := got.ApprovalRecovery(ctx)
	if err != nil || phase.Phase != nextissuancelocal.ScaleApprovalPendingCleanupReview || phase.LocalGeneration != state.LocalGeneration {
		t.Fatal(phase, err)
	}
	again := routedReviewedIntent(t, got, &known[0].Locator, reviewed.Selection.Device, reviewed.ComparedNonce, true)
	if out, e := got.PrepareReviewedDeviceAdmission(ctx, again, x.f.device.signer, x.f.budget, 8192, 16<<20); out != nil || e == nil {
		t.Fatal("after-replacement recovery session authorized new issuance", out, e)
	}

	wrong := *again
	wrong.ComparedNonce[0] ^= 1
	provider.deny = true
	if out, e := got.ResumeReviewedDeviceAdmission(ctx, &wrong, 8192, state.LocalGeneration); out != nil || e == nil {
		t.Fatal("fresh cleanup wrong comparison", out, e)
	}
	wrong = *again
	sel := *again.Selection
	sel.Approval[0] ^= 1
	wrong.Selection = &sel
	if out, e := got.ResumeReviewedDeviceAdmission(ctx, &wrong, 8192, state.LocalGeneration); out != nil || e == nil {
		t.Fatal("fresh cleanup wrong selection", out, e)
	}
	assertRoutedServiceFiles(t, probe, card, state, stateWire, path, wrapperWire)
	if x.r.publicationCounts() != before || provider.calls != 1 {
		t.Fatal("invalid fresh cleanup changed provider/signer")
	}
	completed, err := got.ResumeReviewedDeviceAdmission(ctx, again, 8192, state.LocalGeneration)
	if err != nil || *completed.Pin != *state || provider.calls != 1 || provider.closes != 1 {
		t.Fatal(completed, err, provider.calls, provider.closes)
	}
	if p, e := probe.ReadIssuance(ctx, card); p != nil || !errors.Is(e, nextpinlocal.ErrNoCandidateIssuance) {
		t.Fatal(p, e)
	}
	if x.r.publicationCounts() != before {
		t.Fatal("fresh already-next cleanup republished")
	}
	// The existing same-session prior path remains safe and idempotent
	// if exact pending bytes reappear before cleanup durability.
	if err = os.WriteFile(path, wrapperWire, 0o600); err != nil {
		t.Fatal(err)
	}
	another := routedReviewedIntent(t, old, &known[0].Locator, reviewed.Selection.Device, reviewed.ComparedNonce, true)
	clean, err := old.ResumeReviewedDeviceAdmission(ctx, another, 8192, state.LocalGeneration)
	if err != nil || *clean.Pin != *state || provider.calls != 1 || provider.closes != 1 {
		t.Fatal(clean, err, provider.calls, provider.closes)
	}
	if p, e := store.ReadIssuance(ctx, card); p != nil || !errors.Is(e, nextpinlocal.ErrNoCandidateIssuance) {
		t.Fatal(p, e)
	}
	if x.r.publicationCounts() != before {
		t.Fatal("same-session cleanup wrote")
	}
}
func assertRoutedServiceFiles(t *testing.T, store *nextpinlocal.EncryptedAuthorityCheckpointStore, card []byte, state *nexttrust.CandidatePinState, stateWire []byte, path string, pendingWire []byte) {
	t.Helper()
	got, e := os.ReadFile(path)
	if e != nil || !bytes.Equal(got, pendingWire) {
		t.Fatal("pending wrapper changed", e)
	}
	local, err := store.Read(t.Context(), card, state)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := local.Wire()
	if err != nil || !bytes.Equal(raw, stateWire) {
		t.Fatal("current pin changed", err)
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
	if got, err := store.ReadIssuance(ctx, x.f.device.wire); got != nil || !errors.Is(err, nextpinlocal.ErrNoCandidateIssuance) {
		t.Fatal(got, err)
	}
}

func checkRoutedFreshCleanupIdentityRefusal(t *testing.T, f *signedLocalCheckpointFixture, store *nextpinlocal.EncryptedAuthorityCheckpointStore, state *nexttrust.CandidatePinState, known []nexttrust.CandidateOCIRootBinding, b *nextfixtureoci.LocalFixturePublicationBudget, provider *signedServiceTestProvider) {
	t.Helper()
	x := f.x
	ctx := t.Context()
	access := f.access
	access.Identity = nil
	other, pair := fixtureDeviceSeed(t, 245)
	req := &nextissuancelocal.RoutedMembershipAccess{Expected: state, Access: access, Card: other.wire, KnownJoins: known}
	identity := func(context.Context) (*agefile.HybridIdentity, error) { return f.access.Identity, nil }
	if got, e := nextissuancelocal.NewRoutedMembership(ctx, store, x.host, testControlRepo, testDataRepo, *b, req, x.f.budget.Fixture, identity, provider.get); got != nil || e == nil {
		t.Fatal("fresh cleanup wrong card", got, e)
	}
	req.Card = x.f.device.wire
	wrong := func(context.Context) (*agefile.HybridIdentity, error) { return pair.Identity, nil }
	if got, e := nextissuancelocal.NewRoutedMembership(ctx, store, x.host, testControlRepo, testDataRepo, *b, req, x.f.budget.Fixture, wrong, provider.get); got != nil || e == nil {
		t.Fatal("fresh cleanup wrong recipient identity", got, e)
	}
	req.KnownJoins = slices.Clone(known)
	req.KnownJoins[0].Manifest[0] ^= 1
	if got, e := nextissuancelocal.NewRoutedMembership(ctx, store, x.host, testControlRepo, testDataRepo, *b, req, x.f.budget.Fixture, identity, provider.get); got != nil || e == nil {
		t.Fatal("fresh cleanup wrong explicit Join", got, e)
	}
	stale := *state
	stale.LocalGeneration++
	req.Expected = &stale
	req.KnownJoins = known
	if got, e := nextissuancelocal.NewRoutedMembership(ctx, store, x.host, testControlRepo, testDataRepo, *b, req, x.f.budget.Fixture, identity, provider.get); got != nil || e == nil {
		t.Fatal("fresh cleanup stale pin", got, e)
	}
}
