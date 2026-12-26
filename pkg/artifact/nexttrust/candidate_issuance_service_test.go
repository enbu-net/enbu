package nexttrust_test

import (
	"bytes"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/nextfixtureoci"
	"github.com/enbu-net/enbu/pkg/artifact/nextissuancelocal"
	"github.com/enbu-net/enbu/pkg/artifact/nextpinlocal"
	"github.com/enbu-net/enbu/pkg/artifact/nextrepo"
	"github.com/enbu-net/enbu/pkg/artifact/nexttrust"
)

type issuanceFaultRegistry struct {
	r              *fixturePublishingRegistry
	mu             sync.Mutex
	method, path   string
	after          bool
	enabled        bool
	hits, accepted int
}

func (f *issuanceFaultRegistry) ServeHTTP(w http.ResponseWriter, req *http.Request) {
	f.mu.Lock()
	match := f.enabled && req.Method == f.method && req.URL.Path == f.path
	after := f.after
	if match {
		f.hits++
	}
	f.mu.Unlock()
	if !match {
		f.r.ServeHTTP(w, req)
		return
	}
	if after {
		rec := httptest.NewRecorder()
		f.r.ServeHTTP(rec, req)
		if rec.Code == http.StatusCreated {
			f.mu.Lock()
			f.accepted++
			f.mu.Unlock()
		}
	}
	http.Error(w, "synthetic interrupted publication/readback", http.StatusBadRequest)
}
func (f *issuanceFaultRegistry) disable() (int, int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.enabled = false
	return f.hits, f.accepted
}

type issuanceServiceCase struct {
	f         actualCutAuthorFixture
	plan      *nexttrust.CandidateFirstCutPlan
	prepared  *nexttrust.VerifiedCandidateIssuance
	fault     *issuanceFaultRegistry
	host, dir string
	base      []nexttrust.CandidateOCIRootBinding
	b         *nextfixtureoci.LocalFixturePublicationBudget
}

func newIssuanceServiceCase(t *testing.T) *issuanceServiceCase {
	t.Helper()
	return newIssuanceServiceCaseMode(t, false)
}
func newIssuanceServiceCaseMode(t *testing.T, positional bool) *issuanceServiceCase {
	t.Helper()
	f := buildActualCutAuthorMode(t, false, positional)
	ctx := t.Context()
	plan, err := nextrepo.PrepareCandidateFirstCut(ctx, f.source, &f.input, f.device.signer, f.budget)
	if err != nil {
		t.Fatal(err)
	}
	_, locs, err := nexttrust.BuildCandidateFixtureReader(f.bundles, nexttrust.CandidateFixtureReaderBudget{MaxRoots: 6, MaxObjects: 128, MaxBytes: 16 << 20})
	if err != nil {
		t.Fatal(err)
	}
	fault := &issuanceFaultRegistry{r: newPublishingRegistry()}
	srv := httptest.NewServer(fault)
	t.Cleanup(srv.Close)
	host := strings.TrimPrefix(srv.URL, "http://")
	pub, err := nextfixtureoci.NewLocalFixturePublisher(host, testControlRepo, testDataRepo)
	if err != nil {
		t.Fatal(err)
	}
	b := publicationBudget(9, nextfixtureoci.ReuseUploadedBlobInOperation)
	base, err := pub.Publish(ctx, f.bundles, locs, b)
	if err != nil {
		t.Fatal(err)
	}
	reader, err := nextfixtureoci.NewLocalReader(host, testControlRepo, testDataRepo, base.Bindings, b.Roots)
	if err != nil {
		t.Fatal(err)
	}
	prior, err := nexttrust.VerifyCandidateGenesisPin(ctx, reader, &f.input.Initial, &f.input.InitialCoverage, f.budget.Fixture)
	if err != nil {
		t.Fatal(err)
	}
	prepared, err := nexttrust.PrepareCandidateIssuance(ctx, f.source, &f.input, plan, prior, f.budget.Fixture, 16<<20)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	pin, err := nextpinlocal.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := pin.Commit(ctx, prior, 0); err != nil {
		t.Fatal(err)
	}
	if err := pin.Close(); err != nil {
		t.Fatal(err)
	}
	return &issuanceServiceCase{f: f, plan: plan, prepared: prepared, fault: fault, host: host, dir: dir, base: base.Bindings, b: b}
}
func (x *issuanceServiceCase) open(t *testing.T) (*nextpinlocal.Store, *nextissuancelocal.Service) {
	t.Helper()
	pin, err := nextpinlocal.Open(x.dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = pin.Close() })
	svc, err := nextissuancelocal.New(pin, x.host, testControlRepo, testDataRepo, x.base, *x.b)
	if err != nil {
		t.Fatal(err)
	}
	return pin, svc
}
func (x *issuanceServiceCase) setFault(t *testing.T, root int, method string, after bool) {
	t.Helper()
	locs := []nexttrust.CandidateFixtureLocator{x.plan.Cut.Anchor, x.plan.Cut.Snapshot, x.plan.Cut.Coverage}
	e, err := nexttrust.EncodeCandidateOCIFixtureRoot(&x.plan.Bundles[root], &locs[root], x.b.Roots)
	if err != nil {
		t.Fatal(err)
	}
	x.fault.mu.Lock()
	defer x.fault.mu.Unlock()
	x.fault.method = method
	x.fault.path = "/v2/" + fixtureOCIRepository(&locs[root]) + "/manifests/" + e.Manifest.Digest.String()
	x.fault.after = after
	x.fault.enabled = true
}
func TestCandidateIssuanceServiceEveryPublicationBoundary(t *testing.T) {
	t.Parallel()
	checkCandidateIssuanceBoundaryMode(t, false)
}
func TestCandidatePositionalIssuanceServiceEveryPublicationBoundary(t *testing.T) {
	t.Parallel()
	checkCandidateIssuanceBoundaryMode(t, true)
}
func checkCandidateIssuanceBoundaryMode(t *testing.T, positional bool) {
	t.Helper()
	cases := []struct {
		name   string
		root   int
		method string
		after  bool
	}{
		{"before-snapshot", 1, http.MethodPut, false},
		{"after-snapshot-accept", 1, http.MethodPut, true},
		{"before-coverage", 2, http.MethodPut, false},
		{"after-coverage-accept", 2, http.MethodPut, true},
		{"before-anchor", 0, http.MethodPut, false},
		{"after-anchor-accept", 0, http.MethodPut, true},
		{"fresh-readback", 0, http.MethodGet, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			x := newIssuanceServiceCaseMode(t, positional)
			x.setFault(t, c.root, c.method, c.after)
			ctx := t.Context()
			pin, svc := x.open(t)
			if got, err := svc.Begin(ctx, x.prepared, &x.f.input, x.f.budget.Fixture, 1); got != nil || err == nil {
				t.Fatal(got, err)
			}
			hits, accepted := x.fault.disable()
			if hits == 0 || c.after && accepted == 0 {
				t.Fatal("fault never reached exact actual boundary", hits, accepted)
			}
			p, err := pin.Read(ctx)
			if err != nil || p.LocalGeneration != 1 {
				t.Fatal(p, err)
			}
			pending, err := pin.ReadIssuance(ctx)
			raw, e := x.prepared.Wire()
			if err != nil || e != nil || !bytes.Equal(raw, pending.Wire()) {
				t.Fatal(err, e)
			}
			// Fresh service and state handle; no original plan needed.
			pin, svc = x.open(t)
			if got, err := svc.Resume(ctx, &x.f.input, x.f.budget.Fixture, 0); got != nil || !errors.Is(err, nexttrust.ErrCandidatePinGeneration) {
				t.Fatal(got, err)
			}
			out, err := svc.Resume(ctx, &x.f.input, x.f.budget.Fixture, 1)
			if err != nil || out.LocalGeneration != 2 || out.Value.Anchor != x.plan.Cut.Anchor.Owner {
				t.Fatal(out, err)
			}
			if _, err := pin.ReadIssuance(ctx); !errors.Is(err, nextpinlocal.ErrNoCandidateIssuance) {
				t.Fatal(err)
			}
			before := x.fault.r.publicationCounts()
			out, err = svc.Begin(ctx, x.prepared, &x.f.input, x.f.budget.Fixture, 2)
			if err != nil || out.LocalGeneration != 2 {
				t.Fatal(out, err)
			}
			if after := x.fault.r.publicationCounts(); before != after {
				t.Fatal("completed retry published again", before, after)
			}
			if _, err := svc.Resume(ctx, &x.f.input, x.f.budget.Fixture, 2); !errors.Is(err, nextpinlocal.ErrNoCandidateIssuance) {
				t.Fatal(err)
			}
		})
	}
}
func TestCandidateIssuanceServiceMissingPriorBeforeWrite(t *testing.T) {
	t.Parallel()
	x := newIssuanceServiceCase(t)
	ctx := t.Context()
	pin, svc := x.open(t)
	r := x.fault.r
	binding := x.base[5] // exact existing creation Commit root
	encoded, err := nexttrust.EncodeCandidateOCIFixtureRoot(&x.f.bundles[5], &binding.Locator, x.b.Roots)
	if err != nil {
		t.Fatal(err)
	}
	path := "/v2/" + fixtureOCIRepository(&binding.Locator) + "/manifests/" + encoded.Manifest.Digest.String()
	r.mu.Lock()
	old, ok := r.responses[path]
	delete(r.responses, path)
	r.mu.Unlock()
	if !ok {
		t.Fatal("expected published prior root")
	}
	before := r.publicationCounts()
	if got, err := svc.Begin(ctx, x.prepared, &x.f.input, x.f.budget.Fixture, 1); got != nil || err == nil {
		t.Fatal(got, err)
	}
	if after := r.publicationCounts(); after != before {
		t.Fatal("published despite missing prior", before, after)
	}
	if p, err := pin.Read(ctx); err != nil || p.LocalGeneration != 1 {
		t.Fatal(p, err)
	}
	if _, err := pin.ReadIssuance(ctx); err != nil {
		t.Fatal(err)
	}
	r.mu.Lock()
	r.responses[path] = old
	r.mu.Unlock()
	if out, err := svc.Resume(ctx, &x.f.input, x.f.budget.Fixture, 1); err != nil || out.LocalGeneration != 2 {
		t.Fatal(out, err)
	}
	if _, err := nextissuancelocal.New(pin, "example.com:443", testControlRepo, testDataRepo, x.base, *x.b); !errors.Is(err, artifact.ErrInvalid) && !errors.Is(err, nextfixtureoci.ErrLocalPublishOnly) {
		t.Fatal(err)
	}
}

// A deleted directory entry can reappear after an interrupted/best-effort
// directory sync on some storage. With the exact surviving outbox bytes
// and already advanced pin, the resumed service must never republish.
func TestCandidateIssuanceServicePendingAfterPinCleanup(t *testing.T) {
	t.Parallel()
	x := newIssuanceServiceCase(t)
	ctx := t.Context()
	_, svc := x.open(t)
	if got, err := svc.Begin(ctx, x.prepared, &x.f.input, x.f.budget.Fixture, 1); err != nil || got.LocalGeneration != 2 {
		t.Fatal(got, err)
	}
	raw, err := x.prepared.Wire()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(x.dir, "next-candidate-issuance.cbor"), raw, 0600); err != nil {
		t.Fatal(err)
	}
	before := x.fault.r.publicationCounts()
	pin, svc := x.open(t)
	if got, err := svc.Resume(ctx, &x.f.input, x.f.budget.Fixture, 2); err != nil || got.LocalGeneration != 2 {
		t.Fatal(got, err)
	}
	if after := x.fault.r.publicationCounts(); after != before {
		t.Fatal("already-pinned recovery wrote again", before, after)
	}
	if _, err := pin.ReadIssuance(ctx); !errors.Is(err, nextpinlocal.ErrNoCandidateIssuance) {
		t.Fatal(err)
	}
}
