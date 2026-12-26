//go:build fixture

package nexttrust_test

import (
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
)

func TestCandidateOrdinaryScaleV5AfterRealPinCleanupFixture(t *testing.T) {
	t.Parallel()
	st := newPublicPositionalSeries(t)
	x := st.x
	ctx := t.Context()
	initial := &x.f.input.Initial
	firstIn := st.newJoin(t, 1)
	first := st.step(t, firstIn)
	view := makeHistoricalLateFixtureView(t, st)
	reqs := []nexttrust.CandidateCreationInput{
		{Metadata: nextwire.Metadata{Name: "synthetic after pin A", MediaType: "application/octet-stream", Merge: nextwire.MergeOpaque, Tags: []string{}, Annotations: map[string]string{}}, Data: []byte("A")},
		{Metadata: nextwire.Metadata{Name: "synthetic after pin B", MediaType: "application/octet-stream", Merge: nextwire.MergeOpaque, Tags: []string{}, Annotations: map[string]string{}}, Data: []byte("B")},
	}
	plans, e := nexttrust.PrepareOrdinaryScaleFreshFixturesForTest(ctx, view.source, view.witness, initial, st.prior, x.f.device.signer, reqs, nexttrust.CandidateCreationBudget(x.f.budget))
	if e != nil || len(plans) != 2 {
		t.Fatal("source", e)
	}
	locs := ordinarySource(t, st, []nexttrust.CandidateFixtureBundle{plans[0].Bundle, plans[1].Bundle}, []nexttrust.CandidateFixtureLocator{plans[0].Locator, plans[1].Locator})
	delta := st.delta(t, x.host)
	b := x.f.budget.Fixture
	plan, e := nextrepo.PrepareCandidateScaleOrdinaryCut(ctx, delta, initial, st.prior, locs, x.f.device.signer, x.f.budget)
	if e != nil || plan == nil {
		t.Fatal("author", e)
	}
	retained := maps.Clone(st.owners)
	for _, raw := range plan.Bundles[0].Objects {
		delete(retained, nextwire.ObjectID(sha256.Sum256(raw)))
	}
	ready, e := nexttrust.PrepareCandidateScaleOrdinaryIssuance(ctx, delta, initial, st.prior, locs, plan, retained, b, 16<<20)
	if e != nil || ready == nil {
		t.Fatal("prepare", e)
	}
	raw, e := ready.Wire()
	if e != nil {
		t.Fatal(e)
	}
	if _, e = st.store.StageIssuance(ctx, ready, 2); e != nil {
		t.Fatal("actual stage", e)
	}
	// Actual synthetic immutable writes: Snapshot, Coverage, then Anchor.
	if _, e = x.pub.Publish(ctx, []nexttrust.CandidateFixtureBundle{plan.Bundles[1], plan.Bundles[2], plan.Bundles[0]}, []nexttrust.CandidateFixtureLocator{plan.Cut.Snapshot, plan.Cut.Coverage, plan.Cut.Anchor}, st.budget); e != nil {
		t.Fatal("actual publish", e)
	}
	actual, _ := ordinaryPlanReader(t, st, plan, 0)
	pin, _, e := nexttrust.VerifyCandidatePublishedScaleOrdinaryCut(ctx, actual, initial, st.prior, locs, &plan.Cut, b)
	if e != nil || pin == nil || !pin.IsScaleOrdinary() {
		t.Fatal("actual verified readback", e)
	}
	fault := errors.New("synthetic interrupted after ordinary v5 real pin CAS")
	if state, e := st.store.CompleteIssuanceAfterPinForTest(ctx, pin, 2, func() error { return fault }); state != nil || !errors.Is(e, fault) {
		t.Fatal("after pin fault", e)
	}
	advanced, e := st.store.Read(ctx)
	if e != nil || advanced == nil || advanced.Value.Sequence != 2 || advanced.Value.Anchor != plan.Cut.Anchor.Owner || advanced.LocalGeneration != 3 {
		t.Fatal("real advanced pin", e)
	}
	assertCompactPending(t, st.store, advanced, raw)
	if e = st.store.Close(); e != nil {
		t.Fatal(e)
	}
	st.store, e = nextpinlocal.Open(st.dir)
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { _ = st.store.Close() })
	fresh, e := nextfixtureoci.NewLocalReader(x.host, testControlRepo, testDataRepo, st.bindings, st.budget.Roots)
	if e != nil {
		t.Fatal(e)
	}
	gen, e := nexttrust.VerifyCandidateScaleGenesisAuthority(ctx, fresh, initial, &x.f.input.InitialCoverage, b)
	if e != nil {
		t.Fatal(e)
	}
	_, prior, e := nexttrust.VerifyCandidatePublishedScaleAdmission(ctx, st.delta(t, x.host), initial, gen, firstIn, &first.Cut, b)
	if e != nil || prior == nil {
		t.Fatal("fresh actual prior", e)
	}
	st.prior = nil
	svc, e := nextissuancelocal.NewMembership(st.store, x.host, testControlRepo, testDataRepo, st.bindings, *st.budget)
	if e != nil {
		t.Fatal(e)
	}
	req := &nextissuancelocal.ScaleOrdinaryContext{Initial: initial, Prior: prior, Commits: locs, PriorRoutes: st.routes, Retained: retained, MaxRoutes: st.routeCount() + len(retained)}
	writes := x.r.publicationCounts()
	wrong := *req
	wrong.Commits = locs[:1]
	if p, e := svc.ResumeScaleOrdinary(ctx, &wrong, b, 3); p != nil || e == nil {
		t.Fatal("wrong already-next selection accepted", e)
	}
	assertCompactPending(t, st.store, advanced, raw)
	if p, e := svc.ResumeScaleOrdinary(ctx, req, b, 2); p != nil || !errors.Is(e, nexttrust.ErrCandidatePinGeneration) {
		t.Fatal("stale already-next generation", e)
	}
	assertCompactPending(t, st.store, advanced, raw)
	if writes != x.r.publicationCounts() {
		t.Fatal("wrong already-next wrote")
	}
	m0, b0, _ := x.r.counts()
	done, e := svc.ResumeScaleOrdinary(ctx, req, b, 3)
	if e != nil || done == nil || done.Pin.Value != advanced.Value || done.Pin.LocalGeneration != advanced.LocalGeneration || x.r.publicationCounts() != writes {
		t.Fatal("correct read-only cleanup", e)
	}
	if _, e = st.store.ReadIssuance(ctx); !errors.Is(e, nextpinlocal.ErrNoCandidateIssuance) {
		t.Fatal("pending cleanup", e)
	}
	m1, b1, _ := x.r.counts()
	t.Logf("actual v5 after-real-pin-CAS hook fresh cleanup GET%d/%d, 0 remote writes, same exact local generation%d", m1-m0, b1-b0, done.Pin.LocalGeneration)
}
