package nexttrust_test

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"slices"
	"testing"

	enbuage "github.com/enbu-net/enbu/pkg/age"
	"github.com/enbu-net/enbu/pkg/artifact/nextfixtureoci"
	"github.com/enbu-net/enbu/pkg/artifact/nextpinlocal"
	"github.com/enbu-net/enbu/pkg/artifact/nexttrust"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
	"github.com/fxamacker/cbor/v2"
)

// Exact v4 staged selection survives actual partial registry publication
// and fresh routed administrator store reopening after old data is gone.
func TestCandidateRoutedAuthorityOutboxActualV4FreshRestart(t *testing.T) {
	t.Parallel()
	f := buildSignedLocalCheckpointFixture(t)
	x := f.x
	ctx := t.Context()
	card := x.f.device.wire
	initial := &x.f.input.Initial
	dir := t.TempDir()
	store := prepareRoutedActualStorePrior(t, f, dir)
	second := buildActualScaleSecondOutbox(t, x, f.first, f.retained, f.authority, true)
	alternate := buildActualScaleSecondOutbox(t, x, f.first, f.retained, f.authority, false)
	beforeWrites := x.r.publicationCounts()
	pending, err := store.StageIssuance(ctx, second.prepared, card, 2)
	if err != nil {
		t.Fatal(err)
	}
	exact := pending.Wire()
	if got, e := store.StageIssuance(ctx, alternate.prepared, card, 2); got != nil || !errors.Is(e, nexttrust.ErrCandidateIssuanceConflict) {
		t.Fatal("v3 replaces v4 pending", got, e)
	}
	if x.r.publicationCounts() != beforeWrites {
		t.Fatal("local stage provider write")
	}
	locs := []nexttrust.CandidateFixtureLocator{second.plan.Cut.Anchor, second.plan.Cut.Snapshot, second.plan.Cut.Coverage}
	x.r.mu.Lock()
	x.r.dropNextBlob = true
	x.r.mu.Unlock()
	if got, e := x.pub.Publish(ctx, second.plan.Bundles, locs, second.budget); got != nil || e == nil {
		t.Fatal("expected real partial publication", got, e)
	}
	partialWrites := x.r.publicationCounts()
	if got, e := store.CompleteIssuance(ctx, nil, nil, card, 2); got != nil || !errors.Is(e, nexttrust.ErrCandidateIssuanceConflict) {
		t.Fatal("unknown provider outcome accepted", got, e)
	}
	if got, e := store.Read(ctx, card, &f.state); got == nil || e != nil {
		t.Fatal(got, e)
	}
	if got, e := store.ReadIssuance(ctx, card); e != nil || !slices.Equal(got.Wire(), exact) {
		t.Fatal(got, e)
	}
	if err = store.Close(); err != nil {
		t.Fatal(err)
	}
	f.retireOld(t)
	fresh, err := nextpinlocal.OpenEncryptedAuthorityCheckpoint(dir)
	if err != nil {
		t.Fatal(err)
	}
	obs, err := fresh.Read(ctx, card, &f.state)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := obs.Wire()
	if err != nil {
		t.Fatal(err)
	}
	tr, err := nextfixtureoci.NewLocalReadTransport(x.host, testControlRepo, testDataRepo)
	if err != nil {
		t.Fatal(err)
	}
	prior, err := nexttrust.RestoreCandidateRoutedAuthorityCheckpoint(ctx, tr, &f.access, &f.state, card, raw, second.budget.Roots, x.f.budget.Fixture)
	if err != nil {
		t.Fatal(err)
	}
	pending, err = fresh.ReadIssuance(ctx, card)
	if err != nil || !slices.Equal(exact, pending.Wire()) {
		t.Fatal(pending, err)
	}
	var join nexttrust.CandidateOCIRootBinding
	for _, binding := range second.base {
		if binding.Locator == second.deviceInput.Admission.Approval.Join {
			join = binding
			break
		}
	}
	source, err := nexttrust.CandidateAttachRoutedJoinForTest(prior, join)
	if err != nil {
		t.Fatal(err)
	}
	// Fresh exact reviewer selection is independently compared against
	// the pending's original v4 selection and reconstructed prior proof.
	selection, err := nexttrust.SelectCandidateExistingDevice(ctx, source, initial, prior.Authority, x.input.Approval.ExpectedDevice, x.f.budget.Fixture)
	if err != nil {
		t.Fatal(err)
	}
	input := *second.deviceInput
	input.Existing = *selection
	recovered, err := nexttrust.VerifyRecoveredCandidateScaleDeviceAdmissionIssuance(ctx, source, initial, prior.Authority, &input, pending, second.retained, x.f.budget.Fixture)
	if err != nil {
		t.Fatal(err)
	}
	plan, err := recovered.Plan()
	if err != nil || plan.Cut != second.plan.Cut {
		t.Fatal(plan, err)
	}
	if x.r.publicationCounts() != partialWrites {
		t.Fatal("fresh review/reverify performed provider write")
	}
	pub, err := x.pub.Publish(ctx, plan.Bundles, locs, second.budget)
	if err != nil {
		t.Fatal(err)
	}
	afterWrites := x.r.publicationCounts()
	delta, err := nexttrust.CandidateAttachRoutedCutForTest(prior, source, &plan.Cut, pub.Bindings, second.retained)
	if err != nil {
		t.Fatal(err)
	}
	recovery, err := fresh.ReadRecovery(ctx, card)
	if err != nil {
		t.Fatal(err)
	}
	completion := checkRoutedSameOperationPreparation(t, f, prior, delta, &input, &plan.Cut, pub.Bindings, recovery.Digest)
	receipt, prepared := completion.Receipt, completion.Checkpoint
	next, changed, err := nexttrust.ApplyCandidatePin(&f.state, receipt, 2)
	if err != nil || !changed {
		t.Fatal(next, changed, err)
	}
	if got, e := fresh.CompleteIssuance(ctx, f.receipt, nil, card, 2); got != nil || !errors.Is(e, nexttrust.ErrCandidateIssuanceConflict) {
		t.Fatal("wrong prior completed", got, e)
	}
	result, err := fresh.CompleteIssuance(ctx, receipt, prepared, card, 2)
	if err != nil {
		t.Fatal(err)
	}
	state, err := result.State()
	if err != nil || state != *next || state.Value.Sequence != 2 || state.LocalGeneration != 3 {
		t.Fatal(state, err)
	}
	if got, e := fresh.ReadIssuance(ctx, card); got != nil || !errors.Is(e, nextpinlocal.ErrNoCandidateIssuance) {
		t.Fatal(got, e)
	}
	if x.r.publicationCounts() != afterWrites {
		t.Fatal("local completion wrote provider")
	}
	if err = fresh.Close(); err != nil {
		t.Fatal(err)
	}
	// Remove predecessor data and the answered Join too; the new
	// durable compact checkpoint alone provides the checked local
	// resolver for actual current authority and selected material.
	bindings := append(slices.Clone(second.base), pub.Bindings...)
	removeRoutedOldData(t, f, bindings, f.first.Cut, join.Locator)
	again, err := nextpinlocal.OpenEncryptedAuthorityCheckpoint(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = again.Close() }()
	current, err := again.Read(ctx, card, &state)
	if err != nil {
		t.Fatal(err)
	}
	raw, err = current.Wire()
	if err != nil {
		t.Fatal(err)
	}
	tr, err = nextfixtureoci.NewLocalReadTransport(x.host, testControlRepo, testDataRepo)
	if err != nil {
		t.Fatal(err)
	}
	rebuilt, err := nexttrust.RestoreCandidateRoutedAuthorityCheckpoint(ctx, tr, &f.access, &state, card, raw, second.budget.Roots, x.f.budget.Fixture)
	if err != nil {
		t.Fatal(err)
	}
	witness, err := nexttrust.NewCandidatePinnedCheckpointWitness(rebuilt.Authority)
	if err != nil {
		t.Fatal(err)
	}
	m0, b0, o0 := x.r.counts()
	view, err := nexttrust.ReadCandidatePinnedCheckpoint(ctx, rebuilt.Reader, &f.access, &state.Value, witness, &x.f.creation.Version, x.f.budget.Fixture)
	if err != nil || view.Material == nil || view.Material.Digest != nextwire.Digest(sha256.Sum256(x.f.data)) || view.Material.FetchedChunks != 2 || view.KeyGeneration != 3 {
		t.Fatal(view, err)
	}
	m1, b1, o1 := x.r.counts()
	if o1 != o0 || x.r.publicationCounts() != afterWrites {
		t.Fatal("fresh material read provider write")
	}
	t.Logf("routed v4 partial HEAD/POST/blobPUT/manifestPUT=%d/%d/%d/%d, exact retry=%d/%d/%d/%d, final selected read GET %d/%d", partialWrites.heads-beforeWrites.heads, partialWrites.posts-beforeWrites.posts, partialWrites.blobPuts-beforeWrites.blobPuts, partialWrites.manifestPuts-beforeWrites.manifestPuts, afterWrites.heads-partialWrites.heads, afterWrites.posts-partialWrites.posts, afterWrites.blobPuts-partialWrites.blobPuts, afterWrites.manifestPuts-partialWrites.manifestPuts, m1-m0, b1-b0)
}

func checkRoutedSameOperationPreparation(t *testing.T, f *signedLocalCheckpointFixture, prior *nexttrust.CandidateRoutedAuthorityReopen, source *nexttrust.CandidateDeltaFixtureReader, input *nexttrust.CandidateScaleDeviceAdmissionInput, cut *nexttrust.CandidateFixtureCut, bindings []nexttrust.CandidateOCIRootBinding, digest nexttrust.CandidateLocalDigest) *nexttrust.CandidateRoutedPublication {
	t.Helper()
	ctx := t.Context()
	x := f.x
	initial := &x.f.input.Initial
	card := x.f.device.wire
	m0, b0, o0 := x.r.counts()
	receipt, authority, err := nexttrust.VerifyCandidatePublishedScaleDeviceAdmission(ctx, source, initial, prior.Authority, input, cut, x.f.budget.Fixture)
	if err != nil {
		t.Fatal(err)
	}
	next, changed, err := nexttrust.ApplyCandidatePin(&f.state, receipt, 2)
	if err != nil || !changed {
		t.Fatal(next, changed, err)
	}
	baseline, err := nexttrust.PrepareCandidateRoutedAuthorityCheckpointForOutbox(ctx, next, receipt, authority, source, &f.access, card, x.f.device.signer, digest)
	if err != nil {
		t.Fatal(err)
	}
	m1, b1, o1 := x.r.counts()
	if o1 != o0 {
		t.Fatal("baseline wrote")
	}
	provider := &signedServiceTestProvider{key: x.f.device.signer}
	req := &nexttrust.CandidateRoutedCheckpointPreparation{Current: &f.state, Expected: 2, OutboxDigest: digest, AcquireSigner: provider.get}
	stale := *req
	stale.Expected = 1
	sm0, sb0, so0 := x.r.counts()
	if got, e := nexttrust.VerifyAndPrepareCandidateRoutedScaleDeviceAdmission(ctx, source, initial, prior.Authority, input, cut, x.f.budget.Fixture, &stale); got != nil || e == nil || provider.calls != 0 {
		t.Fatal("stale prior reached signer", got, e, provider.calls)
	}
	sm1, sb1, so1 := x.r.counts()
	if sm0 != sm1 || sb0 != sb1 || so0 != so1 {
		t.Fatal("stale prior reached provider")
	}

	// Actual missing new data blocks independent readback, not merely
	// later preparation; no signer acquisition is allowed.
	for _, binding := range bindings {
		if binding.Locator != cut.Snapshot {
			continue
		}
		path := "/v2/" + fixtureOCIRepository(&binding.Locator) + "/manifests/sha256:" + hex.EncodeToString(binding.Manifest[:])
		x.r.mu.Lock()
		saved, ok := x.r.responses[path]
		delete(x.r.responses, path)
		x.r.mu.Unlock()
		if !ok {
			t.Fatal("actual new snapshot missing from fixture")
		}
		got, e := nexttrust.VerifyAndPrepareCandidateRoutedScaleDeviceAdmission(ctx, source, initial, prior.Authority, input, cut, x.f.budget.Fixture, req)
		x.r.mu.Lock()
		x.r.responses[path] = saved
		x.r.mu.Unlock()
		if got != nil || e == nil || provider.calls != 0 {
			t.Fatal("incomplete readback reached signer", got, e, provider.calls)
		}
	}
	provider.deny = true
	if got, e := nexttrust.VerifyAndPrepareCandidateRoutedScaleDeviceAdmission(ctx, source, initial, prior.Authority, input, cut, x.f.budget.Fixture, req); got != nil || !errors.Is(e, errSignedTestSignerUnavailable) || provider.calls != 1 || provider.closes != 0 {
		t.Fatal("unavailable operation signer", got, e, provider.calls, provider.closes)
	}
	provider.deny = false
	m2, b2, o2 := x.r.counts()
	got, err := nexttrust.VerifyAndPrepareCandidateRoutedScaleDeviceAdmission(ctx, source, initial, prior.Authority, input, cut, x.f.budget.Fixture, req)
	if err != nil || provider.calls != 2 || provider.closes != 1 {
		t.Fatal(got, err, provider.calls, provider.closes)
	}
	m3, b3, o3 := x.r.counts()
	if o3 != o2 || m3-m2 >= m1-m0 || b3-b2 != b1-b0 {
		t.Fatal("same-operation capture counts", m1-m0, b1-b0, m3-m2, b3-b2)
	}
	want, err := baseline.Wire()
	if err != nil {
		t.Fatal(err)
	}
	actual, err := got.Checkpoint.Wire()
	if err != nil {
		t.Fatal(err)
	}
	a := routedPrivateForComparison(t, f, want)
	defer clear(a)
	b := routedPrivateForComparison(t, f, actual)
	defer clear(b)
	if !bytes.Equal(a, b) {
		t.Fatal("retained exact private witness changed")
	}
	gotState, err := got.Checkpoint.State()
	if err != nil || gotState != *next {
		t.Fatal(gotState, err)
	}
	t.Logf("actual readback+compact capture baseline GET %d/%d, same-operation reuse GET %d/%d; exact decrypted witness and local pin equal", m1-m0, b1-b0, m3-m2, b3-b2)
	return got
}
func routedPrivateForComparison(t *testing.T, f *signedLocalCheckpointFixture, wire []byte) []byte {
	t.Helper()
	frame := routedRaw[[][]byte](t, wire)
	body := routedRaw[[]cbor.RawMessage](t, frame[0])
	if len(body) == 3 {
		body = routedRaw[[]cbor.RawMessage](t, body[1])
	}
	ciphertext := routedRaw[[]byte](t, body[6])
	raw, err := enbuage.Decrypt(ciphertext, f.access.Identity)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

// The first/new-person admission uses the same checked combined
// boundary. It must not accidentally depend on a v4 selection.
func TestCandidateRoutedAuthorityCombinedFirstAdmission(t *testing.T) {
	t.Parallel()
	x := buildActualScaleOutboxFixture(t)
	ctx := t.Context()
	initial := &x.f.input.Initial
	plan, retained, _ := x.prepare(t)
	locs := []nexttrust.CandidateFixtureLocator{plan.Cut.Anchor, plan.Cut.Snapshot, plan.Cut.Coverage}
	pub, err := x.pub.Publish(ctx, plan.Bundles, locs, x.budget)
	if err != nil {
		t.Fatal(err)
	}
	bindings := append(slices.Clone(x.bindings), pub.Bindings...)
	base, err := nextfixtureoci.NewLocalReader(x.host, testControlRepo, testDataRepo, bindings, x.budget.Roots)
	if err != nil {
		t.Fatal(err)
	}
	source, err := nexttrust.NewCandidateDeltaFixtureReader(base, []nexttrust.CandidateDeltaControlBinding{{Full: initial.Anchor, Owned: initial.Anchor}, {Full: plan.Cut.Anchor, Owned: plan.Cut.Anchor, Retained: retained}}, len(retained))
	if err != nil {
		t.Fatal(err)
	}
	prior, changed, err := nexttrust.ApplyCandidatePin(nil, x.genesis, 0)
	if err != nil || !changed {
		t.Fatal(prior, changed, err)
	}
	provider := &signedServiceTestProvider{key: x.f.device.signer}
	req := &nexttrust.CandidateRoutedCheckpointPreparation{Current: prior, Expected: 1, AcquireSigner: provider.get}
	writes := x.r.publicationCounts()
	got, err := nexttrust.VerifyAndPrepareCandidateRoutedScaleAdmission(ctx, source, initial, x.authority, x.input, &plan.Cut, x.f.budget.Fixture, req)
	if err != nil || provider.calls != 1 || provider.closes != 1 || x.r.publicationCounts() != writes {
		t.Fatal(got, err, provider.calls, provider.closes)
	}
	state, err := got.Checkpoint.State()
	if err != nil || state.Value.Sequence != 1 || state.LocalGeneration != 2 {
		t.Fatal(state, err)
	}
	status, err := nexttrust.ReadCandidateScaleAuthorityStatus(ctx, source, initial, got.Authority, x.f.budget.Fixture)
	if err != nil || status.Pin != state.Value || status.KeyGeneration != 2 || len(status.Live) != 1 {
		t.Fatal(status, err)
	}
}
