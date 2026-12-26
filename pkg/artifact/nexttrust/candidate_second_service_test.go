package nexttrust_test

import (
	"bytes"
	"encoding/hex"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/nextfixtureoci"
	"github.com/enbu-net/enbu/pkg/artifact/nextissuancelocal"
	"github.com/enbu-net/enbu/pkg/artifact/nextpinlocal"
	"github.com/enbu-net/enbu/pkg/artifact/nextrepo"
	"github.com/enbu-net/enbu/pkg/artifact/nexttrust"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
)

type durableSecondFixture struct {
	f              *actualSecondCutFixture
	fault          *issuanceFaultRegistry
	host, dir      string
	b              *nextfixtureoci.LocalFixturePublicationBudget
	base           []nexttrust.CandidateOCIRootBinding
	genesis, prior *nexttrust.CandidatePinReceipt
	firstPrepared  *nexttrust.VerifiedCandidateIssuance
}

func newDurableSecondFixtureMode(t *testing.T, positional bool) *durableSecondFixture {
	t.Helper()
	f := buildActualSecondCutMode(t, positional)
	ctx := t.Context()
	fault := &issuanceFaultRegistry{r: newPublishingRegistry()}
	srv := httptest.NewServer(fault)
	t.Cleanup(srv.Close)
	host := strings.TrimPrefix(srv.URL, "http://")
	pub, err := nextfixtureoci.NewLocalFixturePublisher(host, testControlRepo, testDataRepo)
	if err != nil {
		t.Fatal(err)
	}
	b := publicationBudget(13, nextfixtureoci.ReuseUploadedBlobInOperation)
	_, locs, err := nexttrust.BuildCandidateFixtureReader(f.updatedBundles, nexttrust.CandidateFixtureReaderBudget{MaxRoots: 10, MaxObjects: 128, MaxBytes: 64 << 20})
	if err != nil {
		t.Fatal(err)
	}
	base, err := pub.Publish(ctx, f.first.bundles, locs[:6], b)
	if err != nil {
		t.Fatal(err)
	}
	reader, err := nextfixtureoci.NewLocalReader(host, testControlRepo, testDataRepo, base.Bindings, b.Roots)
	if err != nil {
		t.Fatal(err)
	}
	genesis, err := nexttrust.VerifyCandidateGenesisPin(ctx, reader, &f.first.input.Initial, &f.first.input.InitialCoverage, f.budget.Fixture)
	if err != nil {
		t.Fatal(err)
	}
	firstPrepared, err := nexttrust.PrepareCandidateIssuance(ctx, f.first.source, &f.first.input, f.previous, genesis, f.budget.Fixture, 16<<20)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	pin, err := nextpinlocal.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = pin.Close() }()
	if _, err := pin.Commit(ctx, genesis, 0); err != nil {
		t.Fatal(err)
	}
	svc, err := nextissuancelocal.New(pin, host, testControlRepo, testDataRepo, base.Bindings, *b)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := svc.Begin(ctx, firstPrepared, &f.first.input, f.budget.Fixture, 1); err != nil || got.LocalGeneration != 2 || got.Value.Sequence != 1 {
		t.Fatal(got, err)
	}
	bindings := append([]nexttrust.CandidateOCIRootBinding{}, base.Bindings...)
	for i := range f.previous.Bundles {
		root, err := nexttrust.EncodeCandidateOCIFixtureRoot(&f.previous.Bundles[i], &locs[6+i], b.Roots)
		if err != nil {
			t.Fatal(err)
		}
		bindings = append(bindings, root.Binding)
	}
	update, err := pub.Publish(ctx, []nexttrust.CandidateFixtureBundle{f.update.Bundle}, []nexttrust.CandidateFixtureLocator{f.update.Locator}, b)
	if err != nil {
		t.Fatal(err)
	}
	bindings = append(bindings, update.Bindings...)
	reader, err = nextfixtureoci.NewLocalReader(host, testControlRepo, testDataRepo, bindings, b.Roots)
	if err != nil {
		t.Fatal(err)
	}
	prior, err := nexttrust.VerifyCandidateFirstCutPin(ctx, reader, &f.first.input, &f.previous.Cut, f.budget.Fixture)
	if err != nil {
		t.Fatal(err)
	}
	return &durableSecondFixture{f: f, fault: fault, host: host, dir: dir, b: b, base: bindings, genesis: genesis, prior: prior, firstPrepared: firstPrepared}
}
func (x *durableSecondFixture) open(t *testing.T) (*nextpinlocal.Store, *nextissuancelocal.Service) {
	t.Helper()
	p, err := nextpinlocal.Open(x.dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = p.Close() })
	s, err := nextissuancelocal.New(p, x.host, testControlRepo, testDataRepo, x.base, *x.b)
	if err != nil {
		t.Fatal(err)
	}
	return p, s
}
func (x *durableSecondFixture) prepare(t *testing.T) (*nexttrust.CandidateCutPlan, *nexttrust.VerifiedCandidateIssuance) {
	t.Helper()
	f := x.f
	plan, err := nextrepo.PrepareCandidateSecondCut(t.Context(), f.updatedSource, &f.input, f.first.device.signer, f.budget)
	if err != nil {
		t.Fatal(err)
	}
	p, err := nexttrust.PrepareCandidateSecondIssuance(t.Context(), f.updatedSource, &f.input, plan, x.prior, f.budget.Fixture, 16<<20)
	if err != nil {
		t.Fatal(err)
	}
	return plan, p
}
func (x *durableSecondFixture) setSecondCoverageFault(t *testing.T, plan *nexttrust.CandidateCutPlan) {
	t.Helper()
	root, err := nexttrust.EncodeCandidateOCIFixtureRoot(&plan.Bundles[2], &plan.Cut.Coverage, x.b.Roots)
	if err != nil {
		t.Fatal(err)
	}
	x.fault.mu.Lock()
	defer x.fault.mu.Unlock()
	x.fault.method = http.MethodPut
	x.fault.path = "/v2/" + fixtureOCIRepository(&plan.Cut.Coverage) + "/manifests/" + root.Manifest.Digest.String()
	x.fault.after = true
	x.fault.enabled = true
}
func TestCandidateSecondDurableIssuanceResumeAndPin(t *testing.T) {
	t.Parallel()
	checkCandidateSecondDurableMode(t, false)
}
func TestCandidatePositionalSecondDurableIssuanceResume(t *testing.T) {
	t.Parallel()
	checkCandidateSecondDurableMode(t, true)
}
func checkCandidateSecondDurableMode(t *testing.T, positional bool) {
	t.Helper()
	x := newDurableSecondFixtureMode(t, positional)
	f := x.f
	ctx := t.Context()
	plan, prepared := x.prepare(t)
	_, sibling := x.prepare(t)
	pin, svc := x.open(t)
	before := x.fault.r.publicationCounts()
	if got, err := svc.BeginSecond(ctx, x.firstPrepared, &f.input, f.budget.Fixture, 2); got != nil || !errors.Is(err, nexttrust.ErrCandidatePinLink) {
		t.Fatal(got, err)
	}
	if got, err := svc.Begin(ctx, prepared, &f.first.input, f.budget.Fixture, 2); got != nil || !errors.Is(err, artifact.ErrInvalid) {
		t.Fatal(got, err)
	}
	if after := x.fault.r.publicationCounts(); after != before {
		t.Fatal("wrong step wrote", before, after)
	}
	x.setSecondCoverageFault(t, plan)
	if got, err := svc.BeginSecond(ctx, prepared, &f.input, f.budget.Fixture, 2); got != nil || err == nil {
		t.Fatal(got, err)
	}
	hits, accepted := x.fault.disable()
	if hits == 0 || accepted == 0 {
		t.Fatal("actual accepted Coverage response fault not reached")
	}
	if got, err := pin.Read(ctx); err != nil || got.LocalGeneration != 2 || got.Value.Sequence != 1 {
		t.Fatal(got, err)
	}
	pending, err := pin.ReadIssuance(ctx)
	raw, e := prepared.Wire()
	if err != nil || e != nil || !bytes.Equal(raw, pending.Wire()) {
		t.Fatal(err, e)
	}
	before = x.fault.r.publicationCounts()
	if got, err := svc.BeginSecond(ctx, sibling, &f.input, f.budget.Fixture, 2); got != nil || !errors.Is(err, nexttrust.ErrCandidateIssuanceConflict) {
		t.Fatal(got, err)
	}
	if got, err := svc.ResumeSecond(ctx, &f.input, f.budget.Fixture, 1); got != nil || !errors.Is(err, nexttrust.ErrCandidatePinGeneration) {
		t.Fatal(got, err)
	}
	if after := x.fault.r.publicationCounts(); after != before {
		t.Fatal("conflict/stale wrote", before, after)
	}
	// The fresh service is given no old prepared plan and cannot re-sign.
	pin, svc = x.open(t)
	if positional {
		checkPositionalPendingFailures(t, x, pin, svc, raw)
	}
	got, err := svc.ResumeSecond(ctx, &f.input, f.budget.Fixture, 2)
	if err != nil || got.LocalGeneration != 3 || got.Value.Sequence != 2 || got.Value.Anchor != plan.Cut.Anchor.Owner {
		t.Fatal(got, err)
	}
	if _, err := pin.ReadIssuance(ctx); !errors.Is(err, nextpinlocal.ErrNoCandidateIssuance) {
		t.Fatal(err)
	}
	before = x.fault.r.publicationCounts()
	got, err = svc.BeginSecond(ctx, prepared, &f.input, f.budget.Fixture, 3)
	if err != nil || got.LocalGeneration != 3 {
		t.Fatal(got, err)
	}
	if after := x.fault.r.publicationCounts(); after != before {
		t.Fatal("completed second retry wrote", before, after)
	}
	if _, err := pin.Commit(ctx, x.prior, 3); !errors.Is(err, nexttrust.ErrCandidatePinRollback) {
		t.Fatal(err)
	}
	verifySecondNoSkip(t, x, plan)
}
func verifySecondNoSkip(t *testing.T, x *durableSecondFixture, plan *nexttrust.CandidateCutPlan) {
	t.Helper()
	ctx := t.Context()
	bind := append([]nexttrust.CandidateOCIRootBinding{}, x.base...)
	locs := []nexttrust.CandidateFixtureLocator{plan.Cut.Anchor, plan.Cut.Snapshot, plan.Cut.Coverage}
	for i := range plan.Bundles {
		root, err := nexttrust.EncodeCandidateOCIFixtureRoot(&plan.Bundles[i], &locs[i], x.b.Roots)
		if err != nil {
			t.Fatal(err)
		}
		bind = append(bind, root.Binding)
	}
	reader, err := nextfixtureoci.NewLocalReader(x.host, testControlRepo, testDataRepo, bind, x.b.Roots)
	if err != nil {
		t.Fatal(err)
	}
	receipt, err := nexttrust.VerifyCandidateSecondCutPin(ctx, reader, &x.f.input, &plan.Cut, x.f.budget.Fixture)
	if err != nil {
		t.Fatal(err)
	}
	p, err := nextpinlocal.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = p.Close() }()
	if _, err := p.Commit(ctx, x.genesis, 0); err != nil {
		t.Fatal(err)
	}
	if _, err := p.Commit(ctx, receipt, 1); !errors.Is(err, nexttrust.ErrCandidatePinLink) {
		t.Fatal(err)
	}
}

// A fresh resume must re-read the exact old positional page. Failure
// must preserve the staged wire and prior pin, with no provider writes.
func checkPositionalPendingFailures(t *testing.T, x *durableSecondFixture, pin *nextpinlocal.Store, svc *nextissuancelocal.Service, raw []byte) {
	t.Helper()
	ctx := t.Context()
	f := x.f
	before := x.fault.r.publicationCounts()
	wrong := f.input
	wrong.Context.First.Initial.PathMode = nexttrust.CandidateFixtureDirectPath
	if got, err := svc.ResumeSecond(ctx, &wrong, f.budget.Fixture, 2); got != nil || err == nil {
		t.Fatal("wrong explicit path mode accepted", err)
	}
	assertPositionalPending(t, pin, raw)
	var page nextwire.ObjectID
	found := false
	for _, wire := range f.first.bundles[2].Objects {
		p, id, err := nextwire.DecodePack(wire, f.budget.Fixture.MaxPackBytes)
		if err == nil && p.Content == nextwire.PathPage {
			page = id
			found = true
			break
		}
	}
	if !found {
		t.Fatal("initial signed positional page missing in fixture")
	}
	x.fault.mu.Lock()
	x.fault.method = http.MethodGet
	x.fault.path = "/v2/" + testControlRepo + "/blobs/sha256:" + hex.EncodeToString(page[:])
	x.fault.after = false
	x.fault.enabled = true
	x.fault.hits = 0
	x.fault.accepted = 0
	x.fault.mu.Unlock()
	if got, err := svc.ResumeSecond(ctx, &f.input, f.budget.Fixture, 2); got != nil || err == nil {
		t.Fatal("failed old selected page read accepted", err)
	}
	hits, _ := x.fault.disable()
	if hits == 0 {
		t.Fatal("actual positional page GET fault not reached")
	}
	assertPositionalPending(t, pin, raw)
	if after := x.fault.r.publicationCounts(); after != before {
		t.Fatal("failed path read or wrong mode wrote", before, after)
	}
	t.Logf("fresh pending resume denied wrong mode and actual old positional page GET failure (%d intercepted), exact pending and pin unchanged", hits)
}
func assertPositionalPending(t *testing.T, pin *nextpinlocal.Store, raw []byte) {
	t.Helper()
	state, err := pin.Read(t.Context())
	if err != nil || state.LocalGeneration != 2 || state.Value.Sequence != 1 {
		t.Fatal("prior changed", err)
	}
	pending, err := pin.ReadIssuance(t.Context())
	if err != nil || !bytes.Equal(raw, pending.Wire()) {
		t.Fatal("pending changed", err)
	}
}
