package nexttrust_test

import (
	"context"
	"errors"
	"slices"
	"testing"

	agefile "filippo.io/age"
	"github.com/enbu-net/enbu/pkg/artifact/nextfixtureoci"
	"github.com/enbu-net/enbu/pkg/artifact/nextissuancelocal"
	"github.com/enbu-net/enbu/pkg/artifact/nextpinlocal"
	"github.com/enbu-net/enbu/pkg/artifact/nexttrust"
	"github.com/enbu-net/enbu/pkg/signing"
)

type signedServiceTestProvider struct {
	key           signing.Signer
	deny          bool
	calls, closes int
}
type signedServiceTestSigner struct {
	signing.Signer
	closed func()
}

func (s signedServiceTestSigner) Close() error { s.closed(); return nil }

var errSignedTestSignerUnavailable = errors.New("synthetic operation signer unavailable")

func (p *signedServiceTestProvider) get(ctx context.Context) (signing.Signer, error) {
	p.calls++
	if p.deny {
		return nil, errSignedTestSignerUnavailable
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return signedServiceTestSigner{Signer: p.key, closed: func() { p.closes++ }}, nil
}
func signedServiceGenesis(t *testing.T, x *actualScaleOutboxFixture) *nextpinlocal.SignedCheckpointStore {
	t.Helper()
	s, err := nextpinlocal.OpenSignedCheckpoint(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	gen, changed, err := nexttrust.ApplyCandidatePin(nil, x.genesis, 0)
	if err != nil || !changed {
		t.Fatal(gen, changed, err)
	}
	p, err := nexttrust.PrepareCandidateSignedLocalCheckpoint(gen, x.genesis, x.authority, x.f.device.wire, x.f.device.signer)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.Commit(t.Context(), x.genesis, p, x.f.device.wire, 0); err != nil {
		t.Fatal(err)
	}
	return s
}
func signedMembershipService(t *testing.T, x *actualScaleOutboxFixture, store *nextpinlocal.SignedCheckpointStore, bindings []nexttrust.CandidateOCIRootBinding, b *nextfixtureoci.LocalFixturePublicationBudget, p *signedServiceTestProvider) *nextissuancelocal.Service {
	t.Helper()
	svc, err := nextissuancelocal.NewSignedMembership(t.Context(), store, x.host, testControlRepo, testDataRepo, bindings, *b, &x.f.input.Initial, x.f.budget.Fixture, p.get)
	if err != nil {
		t.Fatal(err)
	}
	return svc
}
func checkSignedServicePriorPending(t *testing.T, store *nextpinlocal.SignedCheckpointStore, x *actualScaleOutboxFixture, raw []byte) {
	t.Helper()
	v, err := store.Read(t.Context(), x.f.device.wire, nil)
	if err != nil {
		t.Fatal(err)
	}
	p, err := v.State()
	if err != nil || p.Value.Sequence != 0 || p.LocalGeneration != 1 {
		t.Fatal(p, err)
	}
	pending, err := store.ReadIssuance(t.Context())
	if err != nil || !slices.Equal(pending.Wire(), raw) {
		t.Fatal(pending, err)
	}
}
func TestCandidateSignedMembershipSharedServicePartialAndSignerUnavailable(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	x := buildActualScaleOutboxFixture(t)
	plan, retained, prepared := x.prepare(t)
	store := signedServiceGenesis(t, x)
	provider := &signedServiceTestProvider{key: x.f.device.signer}
	before := x.r.publicationCounts()
	badInitial := x.f.input.Initial
	badInitial.Device = x.input.Approval.ExpectedDevice
	if got, e := nextissuancelocal.NewSignedMembership(ctx, store, x.host, testControlRepo, testDataRepo, x.bindings, *x.budget, &badInitial, x.f.budget.Fixture, provider.get); got != nil || e == nil {
		t.Fatal("wrong actual authority identity opened", got, e)
	}
	if provider.calls != 0 || x.r.publicationCounts() != before {
		t.Fatal("bad authority constructor side effect")
	}
	// The original v1 first-Cut API is explicitly unsupported in this
	// signed scale-only profile before any local stage or remote write.
	svc := signedMembershipService(t, x, store, x.bindings[:len(x.bindings)-1], x.budget, provider)
	if got, e := svc.Begin(ctx, prepared, &x.f.input, x.f.budget.Fixture, 1); got != nil || !errors.Is(e, nexttrust.ErrHandoverUnsupported) {
		t.Fatal(got, e)
	}
	if got, e := store.ReadIssuance(ctx); got != nil || !errors.Is(e, nextpinlocal.ErrNoCandidateIssuance) {
		t.Fatal(got, e)
	}
	if x.r.publicationCounts() != before || provider.calls != 0 {
		t.Fatal("unsupported step side effect")
	}
	svc = signedMembershipService(t, x, store, x.bindings, x.budget, provider)
	initial := &x.f.input.Initial
	req := &nextissuancelocal.ScaleAdmissionContext{Initial: initial, Prior: x.authority, Admission: x.input, PriorRoutes: []nexttrust.CandidateDeltaControlBinding{{Full: initial.Anchor, Owned: initial.Anchor}}, Retained: retained, MaxRoutes: len(retained)}
	exact, err := prepared.Wire()
	if err != nil {
		t.Fatal(err)
	}
	x.r.mu.Lock()
	x.r.dropNextBlob = true
	x.r.mu.Unlock()
	if got, e := svc.BeginScaleAdmission(ctx, prepared, req, x.f.budget.Fixture, 1); got != nil || e == nil {
		t.Fatal("partial accepted", got, e)
	}
	checkSignedServicePriorPending(t, store, x, exact)
	if provider.calls != 0 {
		t.Fatal("signer used before actual readback")
	}
	// Fresh explicit constructor and independent actual Genesis
	// authority reconstruction. A signer failure *after* successful remote
	// publication/readback still leaves the original signed prior+pending.
	base, err := nextfixtureoci.NewLocalReader(x.host, testControlRepo, testDataRepo, x.bindings, x.budget.Roots)
	if err != nil {
		t.Fatal(err)
	}
	reconstructed, err := nexttrust.VerifyCandidateScaleGenesisAuthority(ctx, base, initial, &x.f.input.InitialCoverage, x.f.budget.Fixture)
	if err != nil {
		t.Fatal(err)
	}
	req.Prior = reconstructed
	provider.deny = true
	svc = signedMembershipService(t, x, store, x.bindings, x.budget, provider)
	if got, e := svc.ResumeScaleAdmission(ctx, req, x.f.budget.Fixture, 1); got != nil || !errors.Is(e, errSignedTestSignerUnavailable) {
		t.Fatal(got, e)
	}
	checkSignedServicePriorPending(t, store, x, exact)
	if provider.calls != 1 || provider.closes != 0 {
		t.Fatal(provider.calls, provider.closes)
	}
	provider.deny = false
	svc = signedMembershipService(t, x, store, x.bindings, x.budget, provider)
	result, err := svc.ResumeScaleAdmission(ctx, req, x.f.budget.Fixture, 1)
	if err != nil || result.Pin.Value.Sequence != 1 || result.Pin.LocalGeneration != 2 {
		t.Fatal(result, err)
	}
	if provider.calls != 2 || provider.closes != 1 {
		t.Fatal(provider.calls, provider.closes)
	}
	if got, e := store.Read(ctx, x.f.device.wire, result.Pin); got == nil || e != nil {
		t.Fatal(got, e)
	}
	if got, e := store.ReadIssuance(ctx); got != nil || !errors.Is(e, nextpinlocal.ErrNoCandidateIssuance) {
		t.Fatal(got, e)
	}
	// A fresh actual readback retry at the already completed position
	// cannot require a new local signature or write to the registry.
	provider.deny = true
	before = x.r.publicationCounts()
	svc = signedMembershipService(t, x, store, x.bindings, x.budget, provider)
	again, err := svc.BeginScaleAdmission(ctx, prepared, req, x.f.budget.Fixture, 2)
	if err != nil || *again.Pin != *result.Pin || provider.calls != 2 || x.r.publicationCounts() != before {
		t.Fatal(again, err, provider.calls)
	}
	current, err := result.Receipt.ScaleAuthority()
	if err != nil {
		t.Fatal(err)
	}
	// Continue through the same existing shared candidate ScaleStatusSession
	// for a real same-person v4 admission, now on the signed store.
	second := buildActualScaleSecondOutbox(t, x, plan, retained, current, true)
	provider.deny = false
	secondService := signedMembershipService(t, x, store, second.base, second.budget, provider)
	access := &nextissuancelocal.ScaleWorkspaceAccess{Initial: initial, Prior: current, PriorRoutes: second.routes, MaxRoutes: len(retained)}
	identity := func(context.Context) (*agefile.HybridIdentity, error) { return initial.Identity, nil }
	session, err := nextissuancelocal.NewScaleStatusSession(secondService, access, x.f.budget.Fixture, identity)
	if err != nil {
		t.Fatal(err)
	}
	selected, err := session.SelectExistingDevice(ctx, x.input.Approval.ExpectedDevice)
	if err != nil || *selected != second.deviceInput.Existing {
		t.Fatal(selected, err)
	}
	ready, err := session.PrepareDeviceAdmission(ctx, second.deviceInput, x.f.device.signer, x.f.budget, 4096, 16<<20)
	if err != nil {
		t.Fatal(err)
	}
	done, err := session.BeginDeviceAdmission(ctx, ready, 4096, 2)
	if err != nil || done.Pin.Value.Sequence != 2 || done.Pin.LocalGeneration != 3 || done.Next == nil || provider.calls != 3 || provider.closes != 2 {
		t.Fatal(done, err, provider.calls, provider.closes)
	}
	status, err := done.Next.Status(ctx)
	if err != nil || status.LocalGeneration != 3 || status.Verified.Pin != done.Pin.Value || status.Verified.KeyGeneration != 3 {
		t.Fatal(status, err)
	}
	t.Logf("shared signed scale runtime v3 partial and post-readback signer failure recovered to seq1/gen2; idempotent retry no signer/write; v4 shared session seq2/gen3; signer acquisitions=%d closes=%d (one unavailable)", provider.calls, provider.closes)
}
