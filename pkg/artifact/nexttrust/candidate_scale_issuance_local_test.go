package nexttrust_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"maps"
	"testing"

	"github.com/enbu-net/enbu/pkg/artifact/nextfixtureoci"
	"github.com/enbu-net/enbu/pkg/artifact/nextissuancelocal"
	"github.com/enbu-net/enbu/pkg/artifact/nextpinlocal"
	"github.com/enbu-net/enbu/pkg/artifact/nextrepo"
	"github.com/enbu-net/enbu/pkg/artifact/nexttrust"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
	"github.com/enbu-net/enbu/pkg/signing"
)

type actualScaleOutboxFixture struct {
	f         actualCutAuthorFixture
	r         *fixturePublishingRegistry
	pub       *nextfixtureoci.LocalFixturePublisher
	host      string
	budget    *nextfixtureoci.LocalFixturePublicationBudget
	bindings  []nexttrust.CandidateOCIRootBinding
	source    *nexttrust.CandidateFixtureOCIReader
	prior     *nexttrust.CandidateDeltaFixtureReader
	authority *nexttrust.CandidateScaleAuthorityReceipt
	genesis   *nexttrust.CandidatePinReceipt
	input     *nexttrust.CandidateScaleAdmissionInput
}

func buildActualScaleOutboxFixture(t *testing.T) *actualScaleOutboxFixture {
	t.Helper()
	return buildActualScaleOutboxMaterialFixture(t, false)
}
func buildActualScaleOutboxMaterialFixture(t *testing.T, blob bool) *actualScaleOutboxFixture {
	t.Helper()
	return buildActualScaleOutboxMode(t, blob, false)
}
func buildActualScaleOutboxMode(t *testing.T, blob, positional bool) *actualScaleOutboxFixture {
	t.Helper()
	f := buildActualCutAuthorMode(t, blob, positional)
	initial := &f.input.Initial
	d, pair := fixtureDeviceSeed(t, 201)
	j, err := nextrepo.PrepareCandidateJoinRequest(t.Context(), &nexttrust.CandidateJoinAuthority{Genesis: initial.Genesis, Grant: initial.Grant.Owner, RootWire: f.bundles[0].Objects[0], GrantWire: f.bundles[1].Objects[0], AuthorityCard: f.bundles[1].Objects[1]}, d.signer, pair.PublicKey, "actual outbox reader", f.budget.Fixture)
	if err != nil {
		t.Fatal(err)
	}
	bundles := append(append([]nexttrust.CandidateFixtureBundle(nil), f.bundles...), j.Bundle)
	_, locs, err := nexttrust.BuildCandidateFixtureReader(bundles, nexttrust.CandidateFixtureReaderBudget{MaxRoots: 16, MaxObjects: 128, MaxBytes: 32 << 20})
	if err != nil {
		t.Fatal(err)
	}
	r := newPublishingRegistry()
	pub, host := useFixturePublisher(t, r)
	b := publicationBudget(len(bundles)+3, nextfixtureoci.ReuseUploadedBlobInOperation)
	base, err := pub.Publish(t.Context(), bundles, locs, b)
	if err != nil {
		t.Fatal(err)
	}
	source, err := nextfixtureoci.NewLocalReader(host, testControlRepo, testDataRepo, base.Bindings, b.Roots)
	if err != nil {
		t.Fatal(err)
	}
	old := initial.Anchor
	delta, err := nexttrust.NewCandidateDeltaFixtureReader(source, []nexttrust.CandidateDeltaControlBinding{{Full: old, Owned: old}}, 0)
	if err != nil {
		t.Fatal(err)
	}
	authority, err := nexttrust.VerifyCandidateScaleGenesisAuthority(t.Context(), source, initial, &f.input.InitialCoverage, f.budget.Fixture)
	if err != nil {
		t.Fatal(err)
	}
	gen, err := nexttrust.VerifyCandidateGenesisPin(t.Context(), source, initial, &f.input.InitialCoverage, f.budget.Fixture)
	if err != nil {
		t.Fatal(err)
	}
	input := &nexttrust.CandidateScaleAdmissionInput{Approval: nexttrust.CandidateReaderApproval{Join: j.Locator, ExpectedDevice: j.Device, ExpectedNonce: j.Nonce, Name: "actual outbox reader"}, Slot: 1, Person: nextwire.PersonID{201}, Commits: []nexttrust.CandidateFixtureLocator{f.creation.Locator}}
	return &actualScaleOutboxFixture{f: f, r: r, pub: pub, host: host, budget: b, bindings: base.Bindings, source: source, prior: delta, authority: authority, genesis: gen, input: input}
}
func (x *actualScaleOutboxFixture) retainedFor(plan *nexttrust.CandidateCutPlan) map[nextwire.ObjectID]nexttrust.CandidateFixtureLocator {
	out := make(map[nextwire.ObjectID]nexttrust.CandidateFixtureLocator)
	for _, raw := range x.f.bundles[2].Objects {
		out[nextwire.ObjectID(sha256.Sum256(raw))] = x.f.input.Initial.Anchor
	}
	for _, raw := range plan.Bundles[0].Objects {
		delete(out, nextwire.ObjectID(sha256.Sum256(raw)))
	}
	return out
}
func (x *actualScaleOutboxFixture) prepare(t *testing.T) (*nexttrust.CandidateCutPlan, map[nextwire.ObjectID]nexttrust.CandidateFixtureLocator, *nexttrust.VerifiedCandidateIssuance) {
	t.Helper()
	plan, err := nextrepo.PrepareCandidateScaleAdmission(t.Context(), x.prior, &x.f.input.Initial, x.authority, x.input, x.f.device.signer, x.f.budget)
	if err != nil {
		t.Fatal(err)
	}
	retained := x.retainedFor(plan)
	p, err := nexttrust.PrepareCandidateScaleAdmissionIssuance(t.Context(), x.prior, &x.f.input.Initial, x.authority, x.input, plan, retained, x.f.budget.Fixture, 16<<20)
	if err != nil {
		t.Fatal(err)
	}
	return plan, retained, p
}
func TestCandidateScaleOutboxActualAdmissionRestart(t *testing.T) {
	t.Parallel()
	checkActualScaleOutboxRestart(t, false)
}
func TestCandidatePositionalScaleOutboxActualAdmissionRestart(t *testing.T) {
	t.Parallel()
	checkActualScaleOutboxRestart(t, true)
}
func checkActualScaleOutboxRestart(t *testing.T, positional bool) {
	t.Helper()
	x := buildActualScaleOutboxMode(t, false, positional)
	ctx := t.Context()
	plan, retained, prepared := x.prepare(t)
	baseCounts := x.r.publicationCounts()
	if p, err := nexttrust.PrepareCandidateScaleAdmissionIssuance(ctx, x.prior, &x.f.input.Initial, x.authority, x.input, plan, nil, x.f.budget.Fixture, 16<<20); p != nil || err == nil {
		t.Fatal("missing retained route accepted", err)
	}
	forged := maps.Clone(retained)
	for id, owner := range forged {
		owner.Manifest[0] ^= 1
		forged[id] = owner
		break
	}
	if len(forged) == 0 {
		t.Fatal("expected retained prior object")
	}
	if p, err := nexttrust.PrepareCandidateScaleAdmissionIssuance(ctx, x.prior, &x.f.input.Initial, x.authority, x.input, plan, forged, x.f.budget.Fixture, 16<<20); p != nil || !errors.Is(err, nexttrust.ErrReference) {
		t.Fatal("different physical owner root accepted", err)
	}
	checkExtraScalePendingObject(t, x, plan, retained)
	dir := t.TempDir()
	s, err := nextpinlocal.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.Commit(ctx, x.genesis, 0); err != nil {
		t.Fatal(err)
	}
	pending, err := s.StageIssuance(ctx, prepared, 1)
	if err != nil {
		t.Fatal(err)
	}
	if err := nexttrust.CheckCandidateScaleDevicePendingHeader(ctx, x.prior, &x.f.input.Initial, x.authority, pending, x.f.budget.Fixture); err == nil {
		t.Fatal("non-device v3 outbox advertised as same-person review")
	}
	exact := pending.Wire()
	if bytes.Contains(exact, []byte(x.input.Approval.Name)) || bytes.Contains(exact, x.f.data) {
		t.Fatal("pending plan contains plaintext intent or artifact")
	}
	_, _, alternate := x.prepare(t)
	if got, err := s.StageIssuance(ctx, alternate, 1); got != nil || !errors.Is(err, nexttrust.ErrCandidateIssuanceConflict) {
		t.Fatal("alternate pending plan", err)
	}
	if x.r.publicationCounts() != baseCounts {
		t.Fatal("pending proof/staging performed a remote write")
	}
	if err = s.Close(); err != nil {
		t.Fatal(err)
	}
	// Interrupt after exact Snapshot publication but before Coverage/Anchor.
	partial, err := x.pub.Publish(ctx, []nexttrust.CandidateFixtureBundle{plan.Bundles[1]}, []nexttrust.CandidateFixtureLocator{plan.Cut.Snapshot}, x.budget)
	if err != nil {
		t.Fatal(err)
	}
	partialSource, err := nextfixtureoci.NewLocalReader(x.host, testControlRepo, testDataRepo, append(append([]nexttrust.CandidateOCIRootBinding(nil), x.bindings...), partial.Bindings...), x.budget.Roots)
	if err != nil {
		t.Fatal(err)
	}
	old := x.f.input.Initial.Anchor
	partialDelta, err := nexttrust.NewCandidateDeltaFixtureReader(partialSource, []nexttrust.CandidateDeltaControlBinding{{Full: old, Owned: old}}, 0)
	if err != nil {
		t.Fatal(err)
	}
	if got, a, err := nexttrust.VerifyCandidatePublishedScaleAdmission(ctx, partialDelta, &x.f.input.Initial, x.authority, x.input, &plan.Cut, x.f.budget.Fixture); got != nil || a != nil || err == nil {
		t.Fatal("partial publication minted receipt", err)
	}
	// Do not reuse the old in-process pending or authority proof; reconstruct actual
	// genesis receipt and recover exact staged bytes with original explicit
	// approved request; no signer is used during recovery.
	x.authority = nil
	s, err = nextpinlocal.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	recovered, err := s.ReadIssuance(ctx)
	if err != nil || !bytes.Equal(exact, recovered.Wire()) {
		t.Fatal(err)
	}
	authority, err := nexttrust.VerifyCandidateScaleGenesisAuthority(ctx, x.source, &x.f.input.Initial, &x.f.input.InitialCoverage, x.f.budget.Fixture)
	if err != nil {
		t.Fatal(err)
	}
	wrong := *x.input
	wrong.Approval.ExpectedNonce[0] ^= 1
	if p, err := nexttrust.VerifyRecoveredCandidateScaleAdmissionIssuance(ctx, x.prior, &x.f.input.Initial, authority, &wrong, recovered, retained, x.f.budget.Fixture); p != nil || err == nil {
		t.Fatal("different original approval accepted", err)
	}
	accepted, err := nexttrust.VerifyRecoveredCandidateScaleAdmissionIssuance(ctx, x.prior, &x.f.input.Initial, authority, x.input, recovered, retained, x.f.budget.Fixture)
	if err != nil {
		t.Fatal(err)
	}
	retry, err := accepted.Plan()
	if err != nil || retry.Cut != plan.Cut {
		t.Fatal(err)
	}
	final, err := x.pub.Publish(ctx, []nexttrust.CandidateFixtureBundle{retry.Bundles[1], retry.Bundles[2], retry.Bundles[0]}, []nexttrust.CandidateFixtureLocator{retry.Cut.Snapshot, retry.Cut.Coverage, retry.Cut.Anchor}, x.budget)
	if err != nil {
		t.Fatal(err)
	}
	actual, err := nextfixtureoci.NewLocalReader(x.host, testControlRepo, testDataRepo, append(append([]nexttrust.CandidateOCIRootBinding(nil), x.bindings...), final.Bindings...), x.budget.Roots)
	if err != nil {
		t.Fatal(err)
	}
	delta, err := nexttrust.NewCandidateDeltaFixtureReader(actual, []nexttrust.CandidateDeltaControlBinding{{Full: old, Owned: old}, {Full: retry.Cut.Anchor, Owned: retry.Cut.Anchor, Retained: retained}}, len(retained))
	if err != nil {
		t.Fatal(err)
	}
	pin, next, err := nexttrust.VerifyCandidatePublishedScaleAdmission(ctx, delta, &x.f.input.Initial, authority, x.input, &retry.Cut, x.f.budget.Fixture)
	if err != nil {
		t.Fatal(err)
	}
	state, err := s.CompleteIssuance(ctx, pin, 1)
	if err != nil {
		t.Fatal(err)
	}
	value, err := next.Value()
	if err != nil || value != state.Value || state.LocalGeneration != 2 || state.Value.Sequence != 1 {
		t.Fatal(state, value, err)
	}
	if _, err = s.ReadIssuance(ctx); !errors.Is(err, nextpinlocal.ErrNoCandidateIssuance) {
		t.Fatal(err)
	}
	completed, err := s.CompleteIssuance(ctx, pin, 2)
	if err != nil || completed.Value != state.Value || completed.LocalGeneration != state.LocalGeneration {
		t.Fatal(completed, err)
	}
	t.Logf("actual scale outbox staged/recovered exact %d signed ciphertext bytes, partial Snapshot denied pin; actual independent publication readback CAS sequence%d/local generation%d; conflict/non-owner/unused inventory/different approval denied, repeated completion idempotent", len(exact), state.Value.Sequence, state.LocalGeneration)
}
func checkExtraScalePendingObject(t *testing.T, x *actualScaleOutboxFixture, plan *nexttrust.CandidateCutPlan, retained map[nextwire.ObjectID]nexttrust.CandidateFixtureLocator) {
	t.Helper()
	extra := *plan
	extra.Bundles = append([]nexttrust.CandidateFixtureBundle(nil), plan.Bundles...)
	extra.Bundles[0].Objects = append(append([][]byte(nil), plan.Bundles[0].Objects...), x.f.bundles[3].Objects[0])
	_, locs, err := nexttrust.BuildCandidateFixtureReader(extra.Bundles, nexttrust.CandidateFixtureReaderBudget{MaxRoots: 3, MaxObjects: 128, MaxBytes: 16 << 20})
	if err != nil {
		t.Fatal(err)
	}
	extra.Cut.Anchor = locs[0]
	if p, err := nexttrust.PrepareCandidateScaleAdmissionIssuance(t.Context(), x.prior, &x.f.input.Initial, x.authority, x.input, &extra, retained, x.f.budget.Fixture, 16<<20); p != nil || !errors.Is(err, nexttrust.ErrCandidateIssuanceInventory) {
		t.Fatal("unused pending object accepted", err)
	}
}

func TestCandidateScaleOutboxServiceResumeAndIdempotentBegin(t *testing.T) {
	t.Parallel()
	checkActualScaleServiceResume(t, false)
}
func TestCandidatePositionalScaleOutboxServiceResume(t *testing.T) {
	t.Parallel()
	checkActualScaleServiceResume(t, true)
}
func checkActualScaleServiceResume(t *testing.T, positional bool) {
	t.Helper()
	x := buildActualScaleOutboxMode(t, false, positional)
	ctx := t.Context()
	plan, retained, prepared := x.prepare(t)
	exact, err := prepared.Wire()
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	store, err := nextpinlocal.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = store.Commit(ctx, x.genesis, 0); err != nil {
		t.Fatal(err)
	}
	newService := func(s *nextpinlocal.Store) *nextissuancelocal.Service {
		svc, err := nextissuancelocal.NewMembership(s, x.host, testControlRepo, testDataRepo, x.bindings, *x.budget)
		if err != nil {
			t.Fatal(err)
		}
		return svc
	}
	initial := &x.f.input.Initial
	request := &nextissuancelocal.ScaleAdmissionContext{Initial: initial, Prior: x.authority, Admission: x.input, PriorRoutes: []nexttrust.CandidateDeltaControlBinding{{Full: initial.Anchor, Owned: initial.Anchor}}, Retained: retained, MaxRoutes: len(retained)}
	svc := newService(store)
	if positional {
		checkPositionalAuthorityMode(t, x, store, svc, request, prepared)
	}
	x.r.mu.Lock()
	x.r.dropNextBlob = true
	x.r.mu.Unlock()
	if got, err := svc.BeginScaleAdmission(ctx, prepared, request, x.f.budget.Fixture, 1); got != nil || err == nil {
		t.Fatal("interrupted publication unexpectedly completed", got, err)
	}
	if pending, err := store.ReadIssuance(ctx); err != nil || !bytes.Equal(pending.Wire(), exact) {
		t.Fatal("pending exact plan lost", err)
	}
	old, err := store.Read(ctx)
	if err != nil || old.Value.Sequence != 0 || old.LocalGeneration != 1 {
		t.Fatal(old, err)
	}
	if err = store.Close(); err != nil {
		t.Fatal(err)
	}
	// No reused scope or old opaque receipt on reopen. Reconstruct from
	// actual signed genesis and existing roots; service receives the
	// same explicitly approved Join and retained-owner route hints.
	x.authority = nil
	request.Prior = nil
	store, err = nextpinlocal.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = store.Close() }()
	request.Prior, err = nexttrust.VerifyCandidateScaleGenesisAuthority(ctx, x.source, initial, &x.f.input.InitialCoverage, x.f.budget.Fixture)
	if err != nil {
		t.Fatal(err)
	}
	svc = newService(store)
	got, err := svc.ResumeScaleAdmission(ctx, request, x.f.budget.Fixture, 1)
	if err != nil || got == nil || got.Pin.Value.Anchor != plan.Cut.Anchor.Owner || got.Pin.LocalGeneration != 2 {
		t.Fatal(got, err)
	}
	current, err := got.Receipt.ScaleAuthority()
	if err != nil {
		t.Fatal(err)
	}
	v, err := current.Value()
	if err != nil || v != got.Pin.Value {
		t.Fatal(v, err)
	}
	if _, err = store.ReadIssuance(ctx); !errors.Is(err, nextpinlocal.ErrNoCandidateIssuance) {
		t.Fatal(err)
	}
	before := x.r.publicationCounts()
	again, err := svc.BeginScaleAdmission(ctx, prepared, request, x.f.budget.Fixture, 2)
	if err != nil || again.Pin.Value != got.Pin.Value || again.Pin.LocalGeneration != 2 || x.r.publicationCounts() != before {
		t.Fatal("completed retry wrote or failed", again, err)
	}
	t.Logf("actual scale service interrupted first publication, exact pending restored and seq%d/gen%d advanced with independent readback; duplicate Begin no new remote writes", got.Pin.Value.Sequence, got.Pin.LocalGeneration)
}

func checkPositionalAuthorityMode(t *testing.T, x *actualScaleOutboxFixture, store *nextpinlocal.Store, svc *nextissuancelocal.Service, req *nextissuancelocal.ScaleAdmissionContext, prepared *nexttrust.VerifiedCandidateIssuance) {
	t.Helper()
	ctx := t.Context()
	before := x.r.publicationCounts()
	m0, b0, _ := x.r.counts()
	wrongInitial := *req.Initial
	wrongInitial.PathMode = nexttrust.CandidateFixtureDirectPath
	wrong := *req
	wrong.Initial = &wrongInitial
	if got, err := svc.BeginScaleAdmission(ctx, prepared, &wrong, x.f.budget.Fixture, 1); got != nil || !errors.Is(err, nexttrust.ErrCandidatePinIdentity) {
		t.Fatal(got, err)
	}
	if _, err := store.ReadIssuance(ctx); !errors.Is(err, nextpinlocal.ErrNoCandidateIssuance) {
		t.Fatal("wrong mode staged", err)
	}
	state, err := store.Read(ctx)
	if err != nil || state.LocalGeneration != 1 {
		t.Fatal(state, err)
	}
	card := x.f.bundles[1].Objects[1]
	if v, err := nexttrust.PrepareCandidateSignedLocalCheckpoint(state, x.genesis, x.authority, card, x.f.device.signer); v != nil || !errors.Is(err, nexttrust.ErrHandoverUnsupported) {
		t.Fatal("positional accepted signed checkpoint", err)
	}
	if v, err := nexttrust.PrepareCandidateEncryptedAuthorityCheckpoint(state, x.genesis, x.authority, card, x.f.device.signer); v != nil || !errors.Is(err, nexttrust.ErrHandoverUnsupported) {
		t.Fatal("positional accepted encrypted checkpoint", err)
	}
	if v, err := nexttrust.NewCandidatePinnedCheckpointWitness(x.authority); v != nil || !errors.Is(err, nexttrust.ErrHandoverUnsupported) {
		t.Fatal("positional accepted direct-only witness", err)
	}
	access := &nexttrust.CandidatePinnedCheckpointAccess{Genesis: req.Initial.Genesis, Root: req.Initial.Root, Grant: req.Initial.Grant, Device: req.Initial.Device, Identity: req.Initial.Identity}
	if v, err := nexttrust.PrepareCandidateRoutedAuthorityCheckpoint(ctx, state, x.genesis, x.authority, x.prior, access, card, x.f.device.signer); v != nil || !errors.Is(err, nexttrust.ErrHandoverUnsupported) {
		t.Fatal("positional accepted routed checkpoint", err)
	}
	signedStore, err := nextpinlocal.OpenSignedCheckpoint(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = signedStore.Close() }()
	provider := func(context.Context) (signing.Signer, error) {
		t.Fatal("unsupported mode acquired signer")
		return nil, nil
	}
	if v, err := nextissuancelocal.NewSignedMembership(ctx, signedStore, x.host, testControlRepo, testDataRepo, x.bindings, *x.budget, req.Initial, x.f.budget.Fixture, provider); v != nil || !errors.Is(err, nexttrust.ErrHandoverUnsupported) {
		t.Fatal("positional accepted unsupported signed service", err)
	}
	if m, b, _ := x.r.counts(); m != m0 || b != b0 {
		t.Fatal("unsupported mode unexpectedly read provider")
	}
	if after := x.r.publicationCounts(); after != before {
		t.Fatal("wrong mode or checkpoint wrote", before, after)
	}
}
