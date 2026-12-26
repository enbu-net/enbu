package nexttrust_test

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"testing"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/nextfixtureoci"
	"github.com/enbu-net/enbu/pkg/artifact/nextissuancelocal"
	"github.com/enbu-net/enbu/pkg/artifact/nextpinlocal"
	"github.com/enbu-net/enbu/pkg/artifact/nextrepo"
	"github.com/enbu-net/enbu/pkg/artifact/nexttrust"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
)

type routeComparisonStep struct {
	in    *nexttrust.CandidateScaleAdmissionInput
	cut   nexttrust.CandidateFixtureCut
	prior *nexttrust.CandidateScaleAuthorityReceipt
}
type routeComparison struct {
	s                   *publicPositionalSeries
	steps               []routeComparisonStep
	transport           nexttrust.CandidateOCITransport
	fullGET, compactGET [2]int
}

func routeEntryCount(routes []nexttrust.CandidateDeltaControlBinding) int {
	n := 0
	for _, r := range routes {
		n += len(r.Retained)
	}
	return n
}
func (s *routeComparison) delta(t *testing.T, routes []nexttrust.CandidateDeltaControlBinding) *nexttrust.CandidateDeltaFixtureReader {
	t.Helper()
	if s.transport == nil {
		s.transport = newRouteComparisonReadTransport(t, s.s.x.host)
	}
	reader, err := nexttrust.NewCandidateFixtureOCIReader(s.transport, s.s.bindings, s.s.budget.Roots)
	if err != nil {
		t.Fatal(err)
	}
	delta, err := nexttrust.NewCandidateDeltaFixtureReader(reader, routes, routeEntryCount(routes))
	if err != nil {
		t.Fatal(err)
	}
	return delta
}
func (s *routeComparison) compact(t *testing.T, routes []nexttrust.CandidateDeltaControlBinding, prior *nexttrust.CandidateScaleAuthorityReceipt) []nexttrust.CandidateDeltaControlBinding {
	t.Helper()
	base := s.delta(t, routes)
	r := s.s.x.r
	m0, b0, o0 := r.counts()
	before := r.publicationCounts()
	compact, err := nexttrust.CurrentCandidateScaleRouteBindings(base, prior)
	if err != nil || len(compact) != len(routes) {
		t.Fatal(err)
	}
	for i := range compact {
		if compact[i].Full != routes[i].Full || compact[i].Owned != routes[i].Owned {
			t.Fatal("owner changed", i)
		}
		if i < len(compact)-1 && len(compact[i].Retained) != 0 {
			t.Fatal("historical map copied", i)
		}
	}
	if !maps.Equal(compact[len(compact)-1].Retained, routes[len(routes)-1].Retained) {
		t.Fatal("current map changed")
	}
	m1, b1, o1 := r.counts()
	if m1 != m0 || b1 != b0 || o1 != o0 || r.publicationCounts() != before {
		t.Fatal("structural compaction observed provider")
	}
	return compact
}
func (s *routeComparison) step(t *testing.T, slot uint64) {
	t.Helper()
	st := s.s
	x := st.x
	ctx := t.Context()
	initial := &x.f.input.Initial
	in := st.newJoin(t, slot)
	prior := st.prior
	full := st.routes
	compact := s.compact(t, full, prior)
	compactDelta := s.delta(t, compact)
	fullDelta := s.delta(t, full)
	plan, err := nextrepo.PrepareCandidateScaleAdmission(ctx, compactDelta, initial, prior, in, x.f.device.signer, x.f.budget)
	if err != nil {
		t.Fatal(slot, "author", err)
	}
	retained := maps.Clone(st.owners)
	for _, raw := range plan.Bundles[0].Objects {
		delete(retained, nextwire.ObjectID(sha256.Sum256(raw)))
	}
	ready := s.comparePending(t, fullDelta, compactDelta, prior, in, plan, retained)
	svc, err := nextissuancelocal.NewMembership(st.store, x.host, testControlRepo, testDataRepo, st.bindings, *st.budget)
	if err != nil {
		t.Fatal(err)
	}
	req := &nextissuancelocal.ScaleAdmissionContext{Initial: initial, Prior: prior, Admission: in, PriorRoutes: compact, Retained: retained, MaxRoutes: routeEntryCount(compact) + len(retained)}
	var out *nextissuancelocal.CandidateIssuanceCompletion
	if slot == 16 {
		out = s.interruptAndResume(t, svc, ready, req, slot)
	} else {
		out, err = svc.BeginScaleAdmission(ctx, ready, req, x.f.budget.Fixture, slot)
	}
	if err != nil || out == nil || out.Pin.Value.Sequence != slot || out.Pin.LocalGeneration != slot+1 || out.Pin.Value.Anchor != plan.Cut.Anchor.Owner {
		t.Fatal(slot, "service", err)
	}
	st.prior, err = out.Receipt.ScaleAuthority()
	if err != nil {
		t.Fatal(err)
	}
	if _, err = st.store.ReadIssuance(ctx); !errors.Is(err, nextpinlocal.ErrNoCandidateIssuance) {
		t.Fatal(err)
	}
	st.appendCut(t, plan, retained)
	compareRoutes := slices.Clone(compact)
	compareRoutes = append(compareRoutes, st.routes[len(st.routes)-1])
	s.comparePublished(t, prior, in, &plan.Cut, st.routes, compareRoutes, out.Pin.Value)
	s.steps = append(s.steps, routeComparisonStep{in: in, cut: plan.Cut, prior: prior})
}
func (s *routeComparison) comparePending(t *testing.T, full, compact *nexttrust.CandidateDeltaFixtureReader, prior *nexttrust.CandidateScaleAuthorityReceipt, in *nexttrust.CandidateScaleAdmissionInput, plan *nexttrust.CandidateCutPlan, retained map[nextwire.ObjectID]nexttrust.CandidateFixtureLocator) *nexttrust.VerifiedCandidateIssuance {
	t.Helper()
	x := s.s.x
	ctx := t.Context()
	initial := &x.f.input.Initial
	before := x.r.publicationCounts()
	a, err := nexttrust.PrepareCandidateScaleAdmissionIssuance(ctx, full, initial, prior, in, plan, retained, x.f.budget.Fixture, 16<<20)
	if err != nil {
		t.Fatal("full prepare", err)
	}
	b, err := nexttrust.PrepareCandidateScaleAdmissionIssuance(ctx, compact, initial, prior, in, plan, retained, x.f.budget.Fixture, 16<<20)
	if err != nil {
		t.Fatal("compact prepare", err)
	}
	ra, e := a.Wire()
	rb, f := b.Wire()
	if e != nil || f != nil || !bytes.Equal(ra, rb) || before != x.r.publicationCounts() {
		t.Fatal("pending changed", e, f)
	}
	return b
}
func (s *routeComparison) comparePublished(t *testing.T, prior *nexttrust.CandidateScaleAuthorityReceipt, in *nexttrust.CandidateScaleAdmissionInput, cut *nexttrust.CandidateFixtureCut, full, compact []nexttrust.CandidateDeltaControlBinding, want nexttrust.CandidatePinValue) {
	t.Helper()
	x := s.s.x
	ctx := t.Context()
	initial := &x.f.input.Initial
	old := x.r.publicationCounts()
	var got [2][2]int
	for i, routes := range [][]nexttrust.CandidateDeltaControlBinding{full, compact} {
		delta := s.delta(t, routes)
		m0, b0, _ := x.r.counts()
		pin, a, err := nexttrust.VerifyCandidatePublishedScaleAdmission(ctx, delta, initial, prior, in, cut, x.f.budget.Fixture)
		if err != nil || pin == nil || a == nil {
			t.Fatal(in.Slot, i, err)
		}
		value, err := a.Value()
		if err != nil || value != want {
			t.Fatal(in.Slot, err)
		}
		m1, b1, _ := x.r.counts()
		got[i] = [2]int{m1 - m0, b1 - b0}
	}
	if got[0] != got[1] || old != x.r.publicationCounts() {
		t.Fatal("fresh selected GET/write difference", in.Slot, got)
	}
	for i := range 2 {
		s.fullGET[i] += got[0][i]
		s.compactGET[i] += got[1][i]
	}
}

type compactRouteMeasureRoot struct {
	_         struct{} `cbor:",toarray"`
	Placement nexttrust.CandidateFixturePlacement
	Role      nexttrust.CandidateFixtureRole
	Owner     nextwire.RecordRef
	Root      nexttrust.CandidateFixtureRootID
	Manifest  nexttrust.CandidateFixtureManifestID
}
type compactRouteMeasureEntry struct {
	_      struct{} `cbor:",toarray"`
	Object nextwire.ObjectID
	Owner  uint64
}
type compactRouteMeasure struct {
	_        struct{} `cbor:",toarray"`
	Roots    []compactRouteMeasureRoot
	Retained [][]compactRouteMeasureEntry
}

// Actual deterministic comparison bytes, not a production format.
func routeMeasureBytes(t *testing.T, routes []nexttrust.CandidateDeltaControlBinding) int {
	t.Helper()
	wire := compactRouteMeasure{Roots: make([]compactRouteMeasureRoot, len(routes)), Retained: make([][]compactRouteMeasureEntry, len(routes))}
	ord := make(map[nexttrust.CandidateFixtureLocator]uint64, len(routes))
	for i, r := range routes {
		loc := r.Owned
		ord[loc] = uint64(i)
		wire.Roots[i] = compactRouteMeasureRoot{Placement: loc.Placement, Role: loc.Role, Owner: loc.Owner, Root: loc.Root, Manifest: loc.Manifest}
	}
	for i, r := range routes {
		rows := make([]compactRouteMeasureEntry, 0, len(r.Retained))
		for id, loc := range r.Retained {
			n, ok := ord[loc]
			if !ok {
				t.Fatal("unknown owner")
			}
			rows = append(rows, compactRouteMeasureEntry{Object: id, Owner: n})
		}
		slices.SortFunc(rows, func(a, b compactRouteMeasureEntry) int { return bytes.Compare(a.Object[:], b.Object[:]) })
		wire.Retained[i] = rows
	}
	raw, err := artifact.EncodeBounded(&wire, 16<<20)
	if err != nil {
		t.Fatal(err)
	}
	return len(raw)
}
func TestCandidateCurrentOnlyRouteComparison17And60(t *testing.T) {
	t.Parallel()
	for _, n := range []int{16, 60} {
		t.Run(fmt.Sprint(n+1), func(t *testing.T) {
			t.Parallel()
			st := newPublicPositionalSeries(t)
			st.budget = publicationBudget(5+1+n*4+3, nextfixtureoci.ReuseUploadedBlobInOperation)
			s := &routeComparison{s: st}
			for slot := 1; slot <= n; slot++ {
				s.step(t, uint64(slot))
			}
			full := st.routes
			compact := s.compact(t, full, st.prior)
			s.compareStatus(t, full, compact)
			s.checkCompactNegative(t, full, compact)
			fullN, compactN := routeEntryCount(full), routeEntryCount(compact)
			fullBytes, compactBytes := routeMeasureBytes(t, full), routeMeasureBytes(t, compact)
			if fullN <= compactN || fullBytes <= compactBytes {
				t.Fatal(fullN, compactN, fullBytes, compactBytes)
			}
			t.Logf("same %d actual public admissions: retained entries%d→%d, canonical comparison bytes%d→%d, fresh independent per-transition GET sums manifest/blob %d/%d→%d/%d", n, fullN, compactN, fullBytes, compactBytes, s.fullGET[0], s.fullGET[1], s.compactGET[0], s.compactGET[1])
			s.checkColdReconstruction(t, compact)
		})
	}
}
func (s *routeComparison) compareStatus(t *testing.T, full, compact []nexttrust.CandidateDeltaControlBinding) {
	t.Helper()
	st := s.s
	x := st.x
	old := x.r.publicationCounts()
	var status [2]*nexttrust.CandidateScaleStatus
	var counts [2][2]int
	for i, routes := range [][]nexttrust.CandidateDeltaControlBinding{full, compact} {
		delta := s.delta(t, routes)
		m0, b0, _ := x.r.counts()
		v, err := nexttrust.ReadCandidateScaleAuthorityStatus(t.Context(), delta, &x.f.input.Initial, st.prior, x.f.budget.Fixture)
		if err != nil || v == nil {
			t.Fatal(i, err)
		}
		m1, b1, _ := x.r.counts()
		status[i] = v
		counts[i] = [2]int{m1 - m0, b1 - b0}
	}
	if !reflect.DeepEqual(status[0], status[1]) || counts[0] != counts[1] || st.x.r.publicationCounts() != old {
		t.Fatal("status or GET changed", counts)
	}
	if len(status[0].Live) != 1 || status[0].HistoryPages != 1 {
		t.Fatal("wrong actual status")
	}
	t.Logf("current exact authority status full vs compact GET%d/%d unchanged, live%d/history%d", counts[0][0], counts[0][1], len(status[0].Live), status[0].HistoryPages)
}
func (s *routeComparison) reconstruct(t *testing.T) (*nexttrust.CandidateScaleAuthorityReceipt, []nexttrust.CandidateDeltaControlBinding, [2]int) {
	t.Helper()
	st := s.s
	x := st.x
	ctx := t.Context()
	initial := &x.f.input.Initial
	source, err := nextfixtureoci.NewLocalReader(x.host, testControlRepo, testDataRepo, st.bindings, st.budget.Roots)
	if err != nil {
		t.Fatal(err)
	}
	m0, b0, _ := x.r.counts()
	prior, err := nexttrust.VerifyCandidateScaleGenesisAuthority(ctx, source, initial, &x.f.input.InitialCoverage, x.f.budget.Fixture)
	if err != nil {
		t.Fatal(err)
	}
	routes := []nexttrust.CandidateDeltaControlBinding{{Full: initial.Anchor, Owned: initial.Anchor}}
	for _, step := range s.steps {
		delta := s.delta(t, routes)
		retained, err := nexttrust.DeriveCandidateScalePublishedRoutes(ctx, delta, prior, &step.cut, 8192)
		if err != nil {
			t.Fatal("derive exact", step.in.Slot, err)
		}
		routes = append(routes, nexttrust.CandidateDeltaControlBinding{Full: step.cut.Anchor, Owned: step.cut.Anchor, Retained: retained})
		_, newPrior, err := nexttrust.VerifyCandidatePublishedScaleAdmission(ctx, s.delta(t, routes), initial, prior, step.in, &step.cut, x.f.budget.Fixture)
		if err != nil {
			t.Fatal("replay", step.in.Slot, err)
		}
		prior = newPrior
		routes = s.compact(t, routes, prior)
	}
	m1, b1, _ := x.r.counts()
	return prior, routes, [2]int{m1 - m0, b1 - b0}
}

func (s *routeComparison) checkColdReconstruction(t *testing.T, compact []nexttrust.CandidateDeltaControlBinding) {
	t.Helper()
	st := s.s
	x := st.x
	ctx := t.Context()
	initial := &x.f.input.Initial
	before := x.r.publicationCounts()
	old := s.steps[2].prior
	if v, err := nexttrust.ReadCandidateScaleAuthorityStatus(ctx, s.delta(t, compact[:3]), initial, old, x.f.budget.Fixture); v != nil || err == nil {
		t.Fatal("historical map omission treated as replay proof", err)
	}
	prior, routes, counts := s.reconstruct(t)
	a, err := prior.Value()
	if err != nil {
		t.Fatal(err)
	}
	b, err := st.prior.Value()
	if err != nil || a != b || !maps.Equal(routes[len(routes)-1].Retained, compact[len(compact)-1].Retained) {
		t.Fatal("reconstructed prior differs", err)
	}
	if x.r.publicationCounts() != before {
		t.Fatal("cold replay wrote")
	}
	state, err := st.store.Read(ctx)
	if err != nil || state.Value != a {
		t.Fatal("durable actual pin differs", err)
	}
	t.Logf("fresh known-chain reconstruction of %d exact admissions GET%d/%d, same final pin and exact latest route map; old compact-context read rejected", len(s.steps), counts[0], counts[1])
}

func (s *routeComparison) interruptAndResume(t *testing.T, svc *nextissuancelocal.Service, ready *nexttrust.VerifiedCandidateIssuance, req *nextissuancelocal.ScaleAdmissionContext, slot uint64) *nextissuancelocal.CandidateIssuanceCompletion {
	t.Helper()
	st := s.s
	x := st.x
	ctx := t.Context()
	raw, err := ready.Wire()
	if err != nil {
		t.Fatal(err)
	}
	priorState, err := st.store.Read(ctx)
	if err != nil {
		t.Fatal(err)
	}
	x.r.mu.Lock()
	x.r.dropNextBlob = true
	x.r.mu.Unlock()
	if v, err := svc.BeginScaleAdmission(ctx, ready, req, x.f.budget.Fixture, slot); v != nil || err == nil {
		t.Fatal("interruption accepted", err)
	}
	assertCompactPending(t, st.store, priorState, raw)
	if err := st.store.Close(); err != nil {
		t.Fatal(err)
	}
	// Fresh store, no prior receipt persisted or reused by reconnect.
	st.store, err = nextpinlocal.Open(st.dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.store.Close() })
	before := x.r.publicationCounts()
	rebuilt, routes, counts := s.reconstruct(t)
	if x.r.publicationCounts() != before {
		t.Fatal("read-only reconstruction published")
	}
	req.Prior = rebuilt
	req.PriorRoutes = routes
	req.MaxRoutes = routeEntryCount(routes) + len(req.Retained)
	svc, err = nextissuancelocal.NewMembership(st.store, x.host, testControlRepo, testDataRepo, st.bindings, *st.budget)
	if err != nil {
		t.Fatal(err)
	}
	bad := *req
	badInitial := *req.Initial
	badInitial.PathMode = nexttrust.CandidateFixtureDirectPath
	bad.Initial = &badInitial
	if v, err := svc.ResumeScaleAdmission(ctx, &bad, x.f.budget.Fixture, slot); v != nil || !errors.Is(err, nexttrust.ErrCandidatePinIdentity) {
		t.Fatal("wrong recovered mode accepted", err)
	}
	assertCompactPending(t, st.store, priorState, raw)
	if x.r.publicationCounts() != before {
		t.Fatal("wrong mode caused write")
	}
	got, err := svc.ResumeScaleAdmission(ctx, req, x.f.budget.Fixture, slot)
	if err != nil {
		t.Fatal("actual compact resume", err)
	}
	t.Logf("actual compact 16th admission interrupted; fresh prior reconstruction GET%d/%d, exact pending/prior pin preserved, actual readback advanced once", counts[0], counts[1])
	return got
}
func assertCompactPending(t *testing.T, store *nextpinlocal.Store, prior *nexttrust.CandidatePinState, raw []byte) {
	t.Helper()
	state, err := store.Read(t.Context())
	if err != nil || *state != *prior {
		t.Fatal("pending changed prior pin", err)
	}
	pending, err := store.ReadIssuance(t.Context())
	if err != nil || !bytes.Equal(raw, pending.Wire()) {
		t.Fatal("pending changed", err)
	}
}

func (s *routeComparison) checkCompactNegative(t *testing.T, full, compact []nexttrust.CandidateDeltaControlBinding) {
	t.Helper()
	st := s.s
	x := st.x
	initial := &x.f.input.Initial
	var leaf nextwire.ObjectID
	found := false
	for _, raw := range x.f.bundles[2].Objects {
		p, id, err := nextwire.DecodePack(raw, x.f.budget.Fixture.MaxPackBytes)
		if err == nil && p.Content == nextwire.TreeLeaf {
			leaf = id
			found = true
			break
		}
	}
	if !found {
		t.Fatal("initial authority leaf missing")
	}
	last := len(compact) - 1
	owner, ok := compact[last].Retained[leaf]
	if !ok || owner != initial.Anchor {
		t.Fatal("actual retained authority leaf owner missing")
	}
	r := x.r
	before := r.publicationCounts()
	state, err := st.store.Read(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	// Missing required route and a structurally eligible but physically
	// wrong old owner must both fail actual selected descriptor binding.
	base := s.delta(t, full)
	bad, err := nexttrust.CurrentCandidateScaleRouteBindings(base, st.prior)
	if err != nil {
		t.Fatal(err)
	}
	delete(bad[last].Retained, leaf)
	s.expectCompactReadFailure(t, bad, "missing retained route")
	bad[last].Retained[leaf] = compact[1].Owned
	s.expectCompactReadFailure(t, bad, "wrong actual prior manifest owner")
	again, err := nexttrust.CurrentCandidateScaleRouteBindings(base, st.prior)
	if err != nil || !maps.Equal(again[last].Retained, compact[last].Retained) {
		t.Fatal("compacted output aliases input map")
	}
	// The selected retained leaf must actually be served and verified.
	leafPath := "/v2/" + testControlRepo + "/blobs/sha256:" + hex.EncodeToString(leaf[:])
	s.withDamagedRetainedObject(t, leafPath, false, func() { s.expectCompactReadFailure(t, compact, "missing old required leaf") })
	initialManifest := x.bindings[2].Manifest
	if x.bindings[2].Locator != owner {
		t.Fatal("unexpected old manifest fixture")
	}
	manifestPath := "/v2/" + testControlRepo + "/manifests/sha256:" + hex.EncodeToString(initialManifest[:])
	s.withDamagedRetainedObject(t, manifestPath, true, func() { s.expectCompactReadFailure(t, compact, "corrupt exact old manifest") })
	if r.publicationCounts() != before {
		t.Fatal("negative compact observations caused writes")
	}
	after, err := st.store.Read(t.Context())
	if err != nil || *after != *state {
		t.Fatal("negative observation changed pin", err)
	}
	// Restored independent read verifies current status again.
	s.compareStatus(t, full, compact)
	t.Log("missing current route, wrong actual owner, missing retained blob and corrupted old manifest all fail closed; copied map and completed pin unchanged")
}
func (s *routeComparison) expectCompactReadFailure(t *testing.T, routes []nexttrust.CandidateDeltaControlBinding, label string) {
	t.Helper()
	st := s.s
	if v, err := nexttrust.ReadCandidateScaleAuthorityStatus(t.Context(), s.delta(t, routes), &st.x.f.input.Initial, st.prior, st.x.f.budget.Fixture); v != nil || err == nil {
		t.Fatal(label, "accepted", err)
	}
}
func (s *routeComparison) withDamagedRetainedObject(t *testing.T, path string, corrupt bool, check func()) {
	t.Helper()
	r := s.s.x.r
	r.mu.Lock()
	saved, ok := r.responses[path]
	if ok {
		if corrupt {
			bad := saved
			bad.body = bytes.Clone(saved.body)
			bad.body[0] ^= 1
			r.responses[path] = bad
		} else {
			delete(r.responses, path)
		}
	}
	r.mu.Unlock()
	if !ok {
		t.Fatal("fixture selected old response missing")
	}
	defer func() { r.mu.Lock(); r.responses[path] = saved; r.mu.Unlock() }()
	check()
}
