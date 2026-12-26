package nexttrust_test

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/enbu-net/enbu/pkg/artifact/nextfixtureoci"
	"github.com/enbu-net/enbu/pkg/artifact/nextissuancelocal"
	"github.com/enbu-net/enbu/pkg/artifact/nextpinlocal"
	"github.com/enbu-net/enbu/pkg/artifact/nextrepo"
	"github.com/enbu-net/enbu/pkg/artifact/nexttrust"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
	"github.com/fxamacker/cbor/v2"
	"github.com/opencontainers/go-digest"
)

type publicPositionalSeries struct {
	x        *actualScaleOutboxFixture
	store    *nextpinlocal.Store
	dir      string
	budget   *nextfixtureoci.LocalFixturePublicationBudget
	bindings []nexttrust.CandidateOCIRootBinding
	routes   []nexttrust.CandidateDeltaControlBinding
	owners   map[nextwire.ObjectID]nexttrust.CandidateFixtureLocator
	prior    *nexttrust.CandidateScaleAuthorityReceipt
}

func newPublicPositionalSeries(t *testing.T) *publicPositionalSeries {
	t.Helper()
	return newPublicPositionalSeriesMode(t, false)
}
func newPublicPositionalSeriesMode(t *testing.T, blob bool) *publicPositionalSeries {
	t.Helper()
	x := buildActualScaleOutboxMode(t, blob, true)
	dir := t.TempDir()
	store, err := nextpinlocal.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	if _, err = store.Commit(t.Context(), x.genesis, 0); err != nil {
		t.Fatal(err)
	}
	old := x.f.input.Initial.Anchor
	s := &publicPositionalSeries{x: x, store: store, dir: dir, budget: publicationBudget(5+1+16*4+3, nextfixtureoci.ReuseUploadedBlobInOperation), bindings: x.bindings, routes: []nexttrust.CandidateDeltaControlBinding{{Full: old, Owned: old}}, owners: make(map[nextwire.ObjectID]nexttrust.CandidateFixtureLocator), prior: x.authority}
	for _, raw := range x.f.bundles[2].Objects {
		s.owners[nextwire.ObjectID(sha256.Sum256(raw))] = old
	}
	return s
}
func (s *publicPositionalSeries) newJoin(t *testing.T, slot uint64) *nexttrust.CandidateScaleAdmissionInput {
	t.Helper()
	if slot == 1 {
		return s.x.input
	}
	if slot > 60 || slot < 2 {
		t.Fatal("test slot outside range", slot)
	}
	x := s.x
	initial := &x.f.input.Initial
	seed := byte(slot) + 120
	d, p := fixtureDeviceSeed(t, seed)
	name := fmt.Sprintf("public positional person %d", slot)
	j, err := nextrepo.PrepareCandidateJoinRequest(t.Context(), &nexttrust.CandidateJoinAuthority{Genesis: initial.Genesis, Grant: initial.Grant.Owner, RootWire: x.f.bundles[0].Objects[0], GrantWire: x.f.bundles[1].Objects[0], AuthorityCard: x.f.bundles[1].Objects[1]}, d.signer, p.PublicKey, name, x.f.budget.Fixture)
	if err != nil {
		t.Fatal(err)
	}
	published, err := x.pub.Publish(t.Context(), []nexttrust.CandidateFixtureBundle{j.Bundle}, []nexttrust.CandidateFixtureLocator{j.Locator}, s.budget)
	if err != nil {
		t.Fatal(err)
	}
	s.bindings = append(s.bindings, published.Bindings...)
	return &nexttrust.CandidateScaleAdmissionInput{Approval: nexttrust.CandidateReaderApproval{Join: j.Locator, ExpectedDevice: j.Device, ExpectedNonce: j.Nonce, Name: name}, Slot: slot, Person: nextwire.PersonID{seed}}
}
func (s *publicPositionalSeries) routeCount() int {
	n := 0
	for _, r := range s.routes {
		n += len(r.Retained)
	}
	return n
}
func (s *publicPositionalSeries) delta(t *testing.T, host string) *nexttrust.CandidateDeltaFixtureReader {
	t.Helper()
	reader, err := nextfixtureoci.NewLocalReader(host, testControlRepo, testDataRepo, s.bindings, s.budget.Roots)
	if err != nil {
		t.Fatal(err)
	}
	delta, err := nexttrust.NewCandidateDeltaFixtureReader(reader, s.routes, s.routeCount())
	if err != nil {
		t.Fatal(err)
	}
	return delta
}
func (s *publicPositionalSeries) step(t *testing.T, in *nexttrust.CandidateScaleAdmissionInput) *nexttrust.CandidateCutPlan {
	t.Helper()
	x := s.x
	ctx := t.Context()
	initial := &x.f.input.Initial
	delta := s.delta(t, x.host)
	plan, err := nextrepo.PrepareCandidateScaleAdmission(ctx, delta, initial, s.prior, in, x.f.device.signer, x.f.budget)
	if err != nil {
		t.Fatal(in.Slot, "author", err)
	}
	retained := maps.Clone(s.owners)
	for _, raw := range plan.Bundles[0].Objects {
		delete(retained, nextwire.ObjectID(sha256.Sum256(raw)))
	}
	ready, err := nexttrust.PrepareCandidateScaleAdmissionIssuance(ctx, delta, initial, s.prior, in, plan, retained, x.f.budget.Fixture, 16<<20)
	if err != nil {
		t.Fatal(in.Slot, "prepare", err)
	}
	svc, err := nextissuancelocal.NewMembership(s.store, x.host, testControlRepo, testDataRepo, s.bindings, *s.budget)
	if err != nil {
		t.Fatal(err)
	}
	req := &nextissuancelocal.ScaleAdmissionContext{Initial: initial, Prior: s.prior, Admission: in, PriorRoutes: s.routes, Retained: retained, MaxRoutes: s.routeCount() + len(retained)}
	m0, b0, _ := x.r.counts()
	writes0 := x.r.publicationCounts()
	out, err := svc.BeginScaleAdmission(ctx, ready, req, x.f.budget.Fixture, in.Slot)
	if err != nil || out == nil || out.Pin.Value.Sequence != in.Slot || out.Pin.LocalGeneration != in.Slot+1 || out.Pin.Value.Anchor != plan.Cut.Anchor.Owner {
		t.Fatal(in.Slot, "service", err)
	}
	m1, b1, _ := x.r.counts()
	writes1 := x.r.publicationCounts()
	if in.Slot == 4 || in.Slot == 16 {
		t.Logf("actual public %d→%d depth growth service GET%d/%d HEAD%d POST%d blobPUT%d manifestPUT%d, introduced%d", in.Slot, in.Slot+1, m1-m0, b1-b0, writes1.heads-writes0.heads, writes1.posts-writes0.posts, writes1.blobPuts-writes0.blobPuts, writes1.manifestPuts-writes0.manifestPuts, len(plan.Bundles[0].Objects))
	}
	if _, err := s.store.ReadIssuance(ctx); !errors.Is(err, nextpinlocal.ErrNoCandidateIssuance) {
		t.Fatal(in.Slot, err)
	}
	s.prior, err = out.Receipt.ScaleAuthority()
	if err != nil {
		t.Fatal(err)
	}
	if err = s.prior.CheckPathMode(nexttrust.CandidateFixturePositionalIndexedPath); err != nil {
		t.Fatal(err)
	}
	s.appendCut(t, plan, retained)
	return plan
}
func (s *publicPositionalSeries) appendCut(t *testing.T, plan *nexttrust.CandidateCutPlan, retained map[nextwire.ObjectID]nexttrust.CandidateFixtureLocator) {
	t.Helper()
	locs := []nexttrust.CandidateFixtureLocator{plan.Cut.Anchor, plan.Cut.Snapshot, plan.Cut.Coverage}
	for i := range locs {
		root, err := nexttrust.EncodeCandidateOCIFixtureRoot(&plan.Bundles[i], &locs[i], s.budget.Roots)
		if err != nil {
			t.Fatal(err)
		}
		s.bindings = append(s.bindings, root.Binding)
	}
	for _, raw := range plan.Bundles[0].Objects {
		s.owners[nextwire.ObjectID(sha256.Sum256(raw))] = plan.Cut.Anchor
	}
	s.routes = append(s.routes, nexttrust.CandidateDeltaControlBinding{Full: plan.Cut.Anchor, Owned: plan.Cut.Anchor, Retained: retained})
}

func TestCandidatePositionalPublicAuthoritySeventeenReaders(t *testing.T) {
	t.Parallel()
	s := newPublicPositionalSeries(t)
	var prior *nexttrust.CandidateScaleAuthorityReceipt
	var plan *nexttrust.CandidateCutPlan
	var in *nexttrust.CandidateScaleAdmissionInput
	for slot := uint64(1); slot <= 16; slot++ {
		in = s.newJoin(t, slot)
		prior = s.prior
		plan = s.step(t, in)
	}
	s.checkIndependentBatch(t, prior, in, plan)
	svc, err := nextissuancelocal.NewMembership(s.store, s.x.host, testControlRepo, testDataRepo, s.bindings, *s.budget)
	if err != nil {
		t.Fatal(err)
	}
	before := s.x.r.publicationCounts()
	status, err := svc.ReadScaleWorkspaceStatus(t.Context(), &nextissuancelocal.ScaleWorkspaceAccess{Initial: &s.x.f.input.Initial, Prior: s.prior, PriorRoutes: s.routes, MaxRoutes: s.routeCount()}, s.x.f.budget.Fixture)
	if err != nil || status == nil || status.LocalGeneration != 17 || status.Verified.KeyGeneration != 17 || len(status.Verified.Live) != 1 || status.Verified.HistoryPages != 1 || status.Verified.RekeyPending {
		t.Fatal(status, err)
	}
	if s.x.r.publicationCounts() != before {
		t.Fatal("status wrote")
	}
	t.Logf("actual public service 17 admitted readers, sequence%d/local generation%d, live%d/history%d, exact retained route entries%d", status.Verified.Pin.Sequence, status.LocalGeneration, len(status.Verified.Live), status.Verified.HistoryPages, s.routeCount())
}

// Wait only on the first occurrence of the two exact selected newly
// introduced interior node GETs. Subsequent sequential independent
// tree checks intentionally do not participate in the barrier.
type publicPathBarrier struct {
	base         http.Handler
	wanted       map[string]bool
	seen         map[string]bool
	mu           sync.Mutex
	gate         chan struct{}
	active, peak int
	timedOut     bool
}

func (h *publicPathBarrier) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	h.mu.Lock()
	wait := r.Method == http.MethodGet && h.wanted[r.URL.Path] && !h.seen[r.URL.Path]
	if wait {
		h.seen[r.URL.Path] = true
		h.active++
		h.peak = max(h.peak, h.active)
		if len(h.seen) == len(h.wanted) {
			close(h.gate)
		}
	}
	h.mu.Unlock()
	if wait {
		defer func() { h.mu.Lock(); h.active--; h.mu.Unlock() }()
		timer := time.NewTimer(3 * time.Second)
		defer timer.Stop()
		select {
		case <-h.gate:
		case <-timer.C:
			h.mu.Lock()
			h.timedOut = true
			h.mu.Unlock()
			http.Error(w, "selected public audit batch timeout", http.StatusGatewayTimeout)
			return
		case <-r.Context().Done():
			return
		}
	}
	h.base.ServeHTTP(w, r)
}
func (s *publicPositionalSeries) checkIndependentBatch(t *testing.T, prior *nexttrust.CandidateScaleAuthorityReceipt, in *nexttrust.CandidateScaleAdmissionInput, plan *nexttrust.CandidateCutPlan) {
	t.Helper()
	wanted := make(map[string]bool)
	for _, raw := range plan.Bundles[0].Objects {
		p, _, err := nextwire.DecodePack(raw, s.x.f.budget.Fixture.MaxPackBytes)
		if err != nil || p.Content != nextwire.TreeNode {
			continue
		}
		var fields []cbor.RawMessage
		if err = cbor.Unmarshal(p.Payload, &fields); err != nil || len(fields) != 6 {
			t.Fatal(err)
		}
		var level, index uint64
		if err = cbor.Unmarshal(fields[1], &level); err != nil {
			t.Fatal(err)
		}
		if err = cbor.Unmarshal(fields[2], &index); err != nil {
			t.Fatal(err)
		}
		if level > 0 && level < 3 && index == in.Slot>>(2*level) {
			wanted["/v2/"+testControlRepo+"/blobs/"+digest.FromBytes(raw).String()] = true
		}
	}
	if len(wanted) != 2 {
		t.Fatal("expected two actual selected node IDs", len(wanted))
	}
	h := &publicPathBarrier{base: s.x.r, wanted: wanted, seen: make(map[string]bool), gate: make(chan struct{})}
	server := httptest.NewServer(h)
	defer server.Close()
	delta := s.delta(t, strings.TrimPrefix(server.URL, "http://"))
	m0, b0, _ := s.x.r.counts()
	before := s.x.r.publicationCounts()
	pin, actual, err := nexttrust.VerifyCandidatePublishedScaleAdmission(t.Context(), delta, &s.x.f.input.Initial, prior, in, &plan.Cut, s.x.f.budget.Fixture)
	if err != nil || pin == nil || actual == nil {
		t.Fatal(err)
	}
	a, err := actual.Value()
	if err != nil || a.Anchor != plan.Cut.Anchor.Owner {
		t.Fatal(a, err)
	}
	h.mu.Lock()
	peak, n, timeout := h.peak, len(h.seen), h.timedOut
	h.mu.Unlock()
	if peak != 2 || n != 2 || timeout || s.x.r.publicationCounts() != before {
		t.Fatal("no true selected HTTP batch", peak, n, timeout)
	}
	m1, b1, _ := s.x.r.counts()
	t.Logf("fresh public independent signed readback at depth3, both exact selected nodes arrived together: peak%d, GET%d/%d, no publication", peak, m1-m0, b1-b0)
	s.checkMissingPublicSelectedNode(t, prior, in, plan, wanted)

}

func (s *publicPositionalSeries) checkMissingPublicSelectedNode(t *testing.T, prior *nexttrust.CandidateScaleAuthorityReceipt, in *nexttrust.CandidateScaleAdmissionInput, plan *nexttrust.CandidateCutPlan, wanted map[string]bool) {
	t.Helper()
	var path string
	for p := range wanted {
		path = p
		break
	}
	r := s.x.r
	r.mu.Lock()
	saved, ok := r.responses[path]
	delete(r.responses, path)
	r.mu.Unlock()
	defer func() { r.mu.Lock(); r.responses[path] = saved; r.mu.Unlock() }()
	if !ok {
		t.Fatal("missing actual test blob")
	}
	before := r.publicationCounts()
	delta := s.delta(t, s.x.host)
	if pin, a, err := nexttrust.VerifyCandidatePublishedScaleAdmission(t.Context(), delta, &s.x.f.input.Initial, prior, in, &plan.Cut, s.x.f.budget.Fixture); pin != nil || a != nil || err == nil {
		t.Fatal("missing selected path object accepted", err)
	}
	if r.publicationCounts() != before {
		t.Fatal("failed independent readback wrote")
	}
	state, err := s.store.Read(t.Context())
	if err != nil || state.Value.Anchor != plan.Cut.Anchor.Owner || state.LocalGeneration != 17 {
		t.Fatal("failed independent observation changed completed pin", state, err)
	}
}
