package nexttrust_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"testing"

	agefile "filippo.io/age"
	"github.com/enbu-net/enbu/pkg/artifact/nextfixtureoci"
	"github.com/enbu-net/enbu/pkg/artifact/nextissuancelocal"
	"github.com/enbu-net/enbu/pkg/artifact/nextpinlocal"
	"github.com/enbu-net/enbu/pkg/artifact/nextrepo"
	"github.com/enbu-net/enbu/pkg/artifact/nexttrust"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
	"github.com/opencontainers/go-digest"
)

type actualScaleSecondOutboxFixture struct {
	first       *actualScaleOutboxFixture
	base        []nexttrust.CandidateOCIRootBinding
	delta       *nexttrust.CandidateDeltaFixtureReader
	routes      []nexttrust.CandidateDeltaControlBinding
	budget      *nextfixtureoci.LocalFixturePublicationBudget
	input       *nexttrust.CandidateScaleAdmissionInput
	deviceInput *nexttrust.CandidateScaleDeviceAdmissionInput
	retained    map[nextwire.ObjectID]nexttrust.CandidateFixtureLocator
	plan        *nexttrust.CandidateCutPlan
	prepared    *nexttrust.VerifiedCandidateIssuance
}

func buildActualScaleSecondOutbox(t *testing.T, x *actualScaleOutboxFixture, first *nexttrust.CandidateCutPlan, firstRetained map[nextwire.ObjectID]nexttrust.CandidateFixtureLocator, current *nexttrust.CandidateScaleAuthorityReceipt, samePerson bool) *actualScaleSecondOutboxFixture {
	t.Helper()
	ctx := t.Context()
	initial := &x.f.input.Initial
	owner := &nexttrust.CandidateJoinAuthority{Genesis: initial.Genesis, Grant: initial.Grant.Owner, RootWire: x.f.bundles[0].Objects[0], GrantWire: x.f.bundles[1].Objects[0], AuthorityCard: x.f.bundles[1].Objects[1]}
	d, pair := fixtureDeviceSeed(t, 202)
	j, err := nextrepo.PrepareCandidateJoinRequest(ctx, owner, d.signer, pair.PublicKey, "second actual reader", x.f.budget.Fixture)
	if err != nil {
		t.Fatal(err)
	}
	budget := publicationBudget(len(x.bindings)+3+1+3, nextfixtureoci.ReuseUploadedBlobInOperation)
	base := append([]nexttrust.CandidateOCIRootBinding(nil), x.bindings...)
	locs := []nexttrust.CandidateFixtureLocator{first.Cut.Anchor, first.Cut.Snapshot, first.Cut.Coverage}
	for i := range first.Bundles {
		encoded, err := nexttrust.EncodeCandidateOCIFixtureRoot(&first.Bundles[i], &locs[i], budget.Roots)
		if err != nil {
			t.Fatal(err)
		}
		base = append(base, encoded.Binding)
	}
	join, err := x.pub.Publish(ctx, []nexttrust.CandidateFixtureBundle{j.Bundle}, []nexttrust.CandidateFixtureLocator{j.Locator}, budget)
	if err != nil {
		t.Fatal(err)
	}
	base = append(base, join.Bindings...)
	source, err := nextfixtureoci.NewLocalReader(x.host, testControlRepo, testDataRepo, base, budget.Roots)
	if err != nil {
		t.Fatal(err)
	}
	routes := []nexttrust.CandidateDeltaControlBinding{{Full: initial.Anchor, Owned: initial.Anchor}, {Full: first.Cut.Anchor, Owned: first.Cut.Anchor, Retained: firstRetained}}
	delta, err := nexttrust.NewCandidateDeltaFixtureReader(source, routes, len(firstRetained))
	if err != nil {
		t.Fatal(err)
	}
	input := &nexttrust.CandidateScaleAdmissionInput{Approval: nexttrust.CandidateReaderApproval{Join: j.Locator, ExpectedDevice: j.Device, ExpectedNonce: j.Nonce, Name: "second actual reader"}, Slot: 2, Person: nextwire.PersonID{202}}
	var deviceInput *nexttrust.CandidateScaleDeviceAdmissionInput
	var plan *nexttrust.CandidateCutPlan
	if samePerson {
		selection, err := nexttrust.SelectCandidateExistingDevice(ctx, delta, initial, current, x.input.Approval.ExpectedDevice, x.f.budget.Fixture)
		if err != nil {
			t.Fatal(err)
		}
		input.Person, input.Slot = x.input.Person, x.input.Slot
		deviceInput = &nexttrust.CandidateScaleDeviceAdmissionInput{Admission: *input, Existing: *selection}
		plan, err = nextrepo.PrepareCandidateScaleDeviceAdmission(ctx, delta, initial, current, deviceInput, x.f.device.signer, x.f.budget)
		if err != nil {
			t.Fatal(err)
		}
	} else {
		plan, err = nextrepo.PrepareCandidateScaleAdmission(ctx, delta, initial, current, input, x.f.device.signer, x.f.budget)
	}
	if err != nil {
		t.Fatal(err)
	}
	retained := make(map[nextwire.ObjectID]nexttrust.CandidateFixtureLocator)
	for _, raw := range x.f.bundles[2].Objects {
		retained[nextwire.ObjectID(sha256.Sum256(raw))] = initial.Anchor
	}
	for _, raw := range first.Bundles[0].Objects {
		retained[nextwire.ObjectID(sha256.Sum256(raw))] = first.Cut.Anchor
	}
	for _, raw := range plan.Bundles[0].Objects {
		delete(retained, nextwire.ObjectID(sha256.Sum256(raw)))
	}
	var prepared *nexttrust.VerifiedCandidateIssuance
	if samePerson {
		prepared, err = nexttrust.PrepareCandidateScaleDeviceAdmissionIssuance(ctx, delta, initial, current, deviceInput, plan, retained, x.f.budget.Fixture, 16<<20)
	} else {
		prepared, err = nexttrust.PrepareCandidateScaleAdmissionIssuance(ctx, delta, initial, current, input, plan, retained, x.f.budget.Fixture, 16<<20)
	}
	if err != nil {
		t.Fatal(err)
	}
	return &actualScaleSecondOutboxFixture{first: x, base: base, delta: delta, routes: routes, budget: budget, input: input, deviceInput: deviceInput, retained: retained, plan: plan, prepared: prepared}
}
func TestCandidateScaleOutboxSecondAdmissionReconstructedPrior(t *testing.T) {
	t.Parallel()
	checkActualScaleOutboxSecond(t, false, false)
}
func TestCandidateSamePersonV4OutboxReconstructedPrior(t *testing.T) {
	t.Parallel()
	checkActualScaleOutboxSecond(t, true, false)
}
func TestCandidatePositionalScaleOutboxSecondAdmission(t *testing.T) {
	t.Parallel()
	checkActualScaleOutboxSecond(t, false, true)
}
func TestCandidatePositionalSamePersonV4OutboxReconstructedPrior(t *testing.T) {
	t.Parallel()
	checkActualScaleOutboxSecond(t, true, true)
}
func checkActualScaleOutboxSecond(t *testing.T, samePerson, positional bool) {
	t.Helper()
	x := buildActualScaleOutboxMode(t, false, positional)
	ctx := t.Context()
	first, firstRetained, prepared := x.prepare(t)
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
	req := &nextissuancelocal.ScaleAdmissionContext{Initial: initial, Prior: x.authority, Admission: x.input, PriorRoutes: []nexttrust.CandidateDeltaControlBinding{{Full: initial.Anchor, Owned: initial.Anchor}}, Retained: firstRetained, MaxRoutes: len(firstRetained)}
	result, err := svc.BeginScaleAdmission(ctx, prepared, req, x.f.budget.Fixture, 1)
	if err != nil {
		t.Fatal(err)
	}
	current, err := result.Receipt.ScaleAuthority()
	if err != nil {
		t.Fatal(err)
	}
	second := buildActualScaleSecondOutbox(t, x, first, firstRetained, current, samePerson)
	secondReq := &nextissuancelocal.ScaleAdmissionContext{Initial: initial, Prior: current, Admission: second.input, PriorRoutes: second.routes, Retained: second.retained, MaxRoutes: len(firstRetained) + len(second.retained)}
	deviceReq := &nextissuancelocal.ScaleDeviceAdmissionContext{Base: *secondReq, Admission: second.deviceInput}
	deviceReq.Base.Admission = nil
	begin := func(expected uint64) (*nextissuancelocal.CandidateIssuanceCompletion, error) {
		if samePerson {
			return svc.BeginScaleDeviceAdmission(ctx, second.prepared, deviceReq, x.f.budget.Fixture, expected)
		}
		return svc.BeginScaleAdmission(ctx, second.prepared, secondReq, x.f.budget.Fixture, expected)
	}
	svc, err = nextissuancelocal.NewMembership(store, x.host, testControlRepo, testDataRepo, second.base, *second.budget)
	if err != nil {
		t.Fatal(err)
	}
	exact, err := second.prepared.Wire()
	if err != nil {
		t.Fatal(err)
	}
	if samePerson {
		before := x.r.publicationCounts()
		wrong := *deviceReq.Admission
		wrong.Existing.Device[0] ^= 1
		req := *deviceReq
		req.Admission = &wrong
		if got, err := svc.BeginScaleDeviceAdmission(ctx, second.prepared, &req, x.f.budget.Fixture, 2); got != nil || !errors.Is(err, nexttrust.ErrCandidateIssuanceConflict) {
			t.Fatal("wrong pre-stage selection", got, err)
		}
		if got, err := svc.BeginScaleAdmission(ctx, second.prepared, secondReq, x.f.budget.Fixture, 2); got != nil || !errors.Is(err, nexttrust.ErrCandidateIssuanceConflict) {
			t.Fatal("wrong pre-stage kind", got, err)
		}
		if _, err := store.ReadIssuance(ctx); !errors.Is(err, nextpinlocal.ErrNoCandidateIssuance) {
			t.Fatal("wrong selection staged", err)
		}
		if x.r.publicationCounts() != before {
			t.Fatal("wrong selection caused writes")
		}
	}
	x.r.mu.Lock()
	x.r.dropNextBlob = true
	x.r.mu.Unlock()
	if got, err := begin(2); got != nil || err == nil {
		t.Fatal("second interruption accepted", got, err)
	}
	if v, err := store.Read(ctx); err != nil || v.Value.Sequence != 1 || v.LocalGeneration != 2 {
		t.Fatal(v, err)
	}
	if p, err := store.ReadIssuance(ctx); err != nil || !bytes.Equal(exact, p.Wire()) {
		t.Fatal(err)
	}
	if err = store.Close(); err != nil {
		t.Fatal(err)
	}
	// Reconstruct prior seq1 actual proof from signed genesis, exact
	// actual published first Anchor and the original explicit first
	// admission approval. No serialized receipt is treated as proof.
	secondReq.Prior = nil
	deviceReq.Base.Prior = nil
	x.authority = nil
	store, err = nextpinlocal.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = store.Close() }()
	gen, err := nexttrust.VerifyCandidateScaleGenesisAuthority(ctx, x.source, initial, &x.f.input.InitialCoverage, x.f.budget.Fixture)
	if err != nil {
		t.Fatal(err)
	}
	_, recovered, err := nexttrust.VerifyCandidatePublishedScaleAdmission(ctx, second.delta, initial, gen, x.input, &first.Cut, x.f.budget.Fixture)
	if err != nil {
		t.Fatal(err)
	}
	secondReq.Prior = recovered
	deviceReq.Base.Prior = recovered
	svc, err = nextissuancelocal.NewMembership(store, x.host, testControlRepo, testDataRepo, second.base, *second.budget)
	if err != nil {
		t.Fatal(err)
	}
	var got *nextissuancelocal.CandidateIssuanceCompletion
	if samePerson {
		if bytes.Contains(exact, []byte(second.input.Approval.Name)) {
			t.Fatal("pending contains plaintext Join name")
		}
		before := x.r.publicationCounts()
		wrong := *deviceReq.Admission
		wrong.Existing.Approval[0] ^= 1
		changed := *deviceReq
		changed.Admission = &wrong
		if v, err := svc.ResumeScaleDeviceAdmission(ctx, &changed, x.f.budget.Fixture, 2); v != nil || !errors.Is(err, nexttrust.ErrCandidateIssuanceConflict) {
			t.Fatal("wrong selection accepted", v, err)
		}
		if v, err := svc.ResumeScaleAdmission(ctx, secondReq, x.f.budget.Fixture, 2); v != nil || !errors.Is(err, nexttrust.ErrCandidateIssuanceConflict) {
			t.Fatal("v4 accepted as v3", v, err)
		}
		if x.r.publicationCounts() != before {
			t.Fatal("wrong selection caused remote writes")
		}
		got, err = svc.ResumeScaleDeviceAdmission(ctx, deviceReq, x.f.budget.Fixture, 2)
	} else {
		got, err = svc.ResumeScaleAdmission(ctx, secondReq, x.f.budget.Fixture, 2)
	}
	if err != nil || got.Pin.Value.Anchor != second.plan.Cut.Anchor.Owner || got.Pin.Value.Sequence != 2 || got.Pin.LocalGeneration != 3 {
		t.Fatal(got, err)
	}
	value, err := got.Receipt.ScaleAuthority()
	if err != nil {
		t.Fatal(err)
	}
	v, err := value.Value()
	if err != nil || v != got.Pin.Value {
		t.Fatal(v, err)
	}
	if _, err = store.ReadIssuance(ctx); !errors.Is(err, nextpinlocal.ErrNoCandidateIssuance) {
		t.Fatal(err)
	}
	before := x.r.publicationCounts()
	again, err := begin(3)
	if err != nil || again.Pin.Value != got.Pin.Value || again.Pin.LocalGeneration != 3 || x.r.publicationCounts() != before {
		t.Fatal("second idempotent retry", again, err)
	}
	t.Logf("actual second scale admission (same-person %t) after reconstructed signed prior authority, partial publication recovered exact pending, seq%d/local gen%d, retry no remote writes", samePerson, got.Pin.Value.Sequence, got.Pin.LocalGeneration)

	checkCurrentScaleWorkspaceStatus(t, store, second, value, recovered, got.Pin, initial)
}

func checkCurrentScaleWorkspaceStatus(t *testing.T, store *nextpinlocal.Store, x *actualScaleSecondOutboxFixture, prior, stale *nexttrust.CandidateScaleAuthorityReceipt, pin *nexttrust.CandidatePinState, initial *nexttrust.CandidateFixtureInput) {
	t.Helper()
	ctx := t.Context()
	bindings := append([]nexttrust.CandidateOCIRootBinding{}, x.base...)
	locs := []nexttrust.CandidateFixtureLocator{x.plan.Cut.Anchor, x.plan.Cut.Snapshot, x.plan.Cut.Coverage}
	for i := range x.plan.Bundles {
		encoded, err := nexttrust.EncodeCandidateOCIFixtureRoot(&x.plan.Bundles[i], &locs[i], x.budget.Roots)
		if err != nil {
			t.Fatal(err)
		}
		bindings = append(bindings, encoded.Binding)
	}
	budget := *x.budget
	budget.Roots.MaxRoots = len(bindings) + 3
	svc, err := nextissuancelocal.NewMembership(store, x.first.host, testControlRepo, testDataRepo, bindings, budget)
	if err != nil {
		t.Fatal(err)
	}
	routes := append([]nexttrust.CandidateDeltaControlBinding{}, x.routes...)
	routes = append(routes, nexttrust.CandidateDeltaControlBinding{Full: x.plan.Cut.Anchor, Owned: x.plan.Cut.Anchor, Retained: x.retained})
	maxRoutes := 0
	for _, r := range routes {
		maxRoutes += len(r.Retained)
	}
	access := &nextissuancelocal.ScaleWorkspaceAccess{Initial: initial, Prior: prior, PriorRoutes: routes, MaxRoutes: maxRoutes}
	before := x.first.r.publicationCounts()
	status, err := svc.ReadScaleWorkspaceStatus(ctx, access, x.first.f.budget.Fixture)
	if err != nil || status == nil || status.LocalGeneration != pin.LocalGeneration || status.Verified.Pin != pin.Value || status.Verified.KeyGeneration != 3 || len(status.Verified.Live) != 1 || status.Verified.HistoryPages != 1 || status.Verified.RekeyPending {
		t.Fatal(status, err)
	}
	older := *access
	older.Prior = stale
	if v, err := svc.ReadScaleWorkspaceStatus(ctx, &older, x.first.f.budget.Fixture); v != nil || !errors.Is(err, nexttrust.ErrCandidatePinLink) {
		t.Fatal("stale receipt accepted", v, err)
	}
	_, wrongPair := fixtureDeviceSeed(t, 244)
	wrongInitial := *initial
	wrongInitial.Identity = wrongPair.Identity
	wrong := *access
	wrong.Initial = &wrongInitial
	if v, err := svc.ReadScaleWorkspaceStatus(ctx, &wrong, x.first.f.budget.Fixture); v != nil || err == nil {
		t.Fatal("wrong authority identity accepted")
	}
	path := "/v2/" + testDataRepo + "/blobs/" + digest.FromBytes(x.plan.Bundles[1].Objects[0]).String()
	x.first.r.mu.Lock()
	saved, ok := x.first.r.responses[path]
	delete(x.first.r.responses, path)
	x.first.r.mu.Unlock()
	if !ok {
		t.Fatal("missing fixture blob")
	}
	if v, err := svc.ReadScaleWorkspaceStatus(ctx, access, x.first.f.budget.Fixture); v != nil || err == nil {
		t.Fatal("receipt alone accepted missing Snapshot")
	}
	x.first.r.mu.Lock()
	x.first.r.responses[path] = saved
	x.first.r.mu.Unlock()
	identity := func(context.Context) (*agefile.HybridIdentity, error) { return initial.Identity, nil }
	session, err := nextissuancelocal.NewScaleStatusSession(svc, access, x.first.f.budget.Fixture, identity)
	if err != nil {
		t.Fatal(err)
	}
	staleSession, err := nextissuancelocal.NewScaleStatusSession(svc, &older, x.first.f.budget.Fixture, identity)
	if err != nil {
		t.Fatal(err)
	}
	checkCandidateStatusSession(t, session, staleSession, status)
	if x.first.r.publicationCounts() != before {
		t.Fatal("status caused publication")
	}
	t.Logf("actual read-only pinned status seq%d/local gen%d/key gen%d, live%d, history pages%d", status.Verified.Pin.Sequence, status.LocalGeneration, status.Verified.KeyGeneration, len(status.Verified.Live), status.Verified.HistoryPages)
}
