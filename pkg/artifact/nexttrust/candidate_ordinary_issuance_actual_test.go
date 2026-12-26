package nexttrust_test

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"maps"
	"os"
	"slices"
	"testing"

	"github.com/enbu-net/enbu/pkg/artifact/nextfixtureoci"
	"github.com/enbu-net/enbu/pkg/artifact/nextissuancelocal"
	"github.com/enbu-net/enbu/pkg/artifact/nextpinlocal"
	"github.com/enbu-net/enbu/pkg/artifact/nextrepo"
	"github.com/enbu-net/enbu/pkg/artifact/nexttrust"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
)

func ordinaryRejectedCheckpointModes(t *testing.T, ready *nexttrust.VerifiedCandidateIssuance, receipt *nexttrust.CandidatePinReceipt) {
	t.Helper()
	ctx := t.Context()
	dir := t.TempDir()
	signed, e := nextpinlocal.OpenSignedCheckpoint(dir)
	if e != nil {
		t.Fatal(e)
	}
	defer func() { _ = signed.Close() }()
	before, e := os.ReadDir(dir)
	if e != nil {
		t.Fatal(e)
	}
	if p, e := signed.StageIssuance(ctx, ready, nil, 2); p != nil || !errors.Is(e, nexttrust.ErrHandoverUnsupported) {
		t.Fatal("signed low-level stage", e)
	}
	if p, e := signed.Commit(ctx, receipt, nil, nil, 2); p != nil || !errors.Is(e, nexttrust.ErrHandoverUnsupported) {
		t.Fatal("signed low-level commit", e)
	}
	if p, e := signed.CompleteIssuance(ctx, receipt, nil, nil, 2); p != nil || !errors.Is(e, nexttrust.ErrHandoverUnsupported) {
		t.Fatal("signed low-level complete", e)
	}
	after, e := os.ReadDir(dir)
	if e != nil || len(before) != len(after) {
		t.Fatal("signed low-level write", e)
	}
	other := t.TempDir()
	routed, e := nextpinlocal.OpenEncryptedAuthorityCheckpoint(other)
	if e != nil {
		t.Fatal(e)
	}
	defer func() { _ = routed.Close() }()
	before, e = os.ReadDir(other)
	if e != nil {
		t.Fatal(e)
	}
	if p, e := routed.StageIssuance(ctx, ready, nil, 2); p != nil || !errors.Is(e, nexttrust.ErrHandoverUnsupported) {
		t.Fatal("routed low-level stage", e)
	}
	if p, e := routed.Commit(ctx, receipt, nil, nil, 2); p != nil || !errors.Is(e, nexttrust.ErrHandoverUnsupported) {
		t.Fatal("routed low-level commit", e)
	}
	if p, e := routed.CompleteIssuance(ctx, receipt, nil, nil, 2); p != nil || !errors.Is(e, nexttrust.ErrHandoverUnsupported) {
		t.Fatal("routed low-level complete", e)
	}
	after, e = os.ReadDir(other)
	if e != nil || len(before) != len(after) {
		t.Fatal("routed low-level write", e)
	}
}

func TestCandidateOrdinaryScaleIssuanceV5FreshPartialRetry(t *testing.T) {
	t.Parallel()
	st := newPublicPositionalSeries(t)
	x := st.x
	ctx := t.Context()
	initial := &x.f.input.Initial
	firstIn := st.newJoin(t, 1)
	first := st.step(t, firstIn)
	view := makeHistoricalLateFixtureView(t, st)
	values := [][]byte{[]byte("ordinary pending first opaque value"), []byte("ordinary pending second opaque value")}
	reqs := make([]nexttrust.CandidateCreationInput, 2)
	for i := range reqs {
		reqs[i] = nexttrust.CandidateCreationInput{Metadata: nextwire.Metadata{Name: "synthetic ordinary pending name", MediaType: "application/octet-stream", Merge: nextwire.MergeOpaque, Tags: []string{}, Annotations: map[string]string{}}, Data: values[i]}
	}
	plans, e := nexttrust.PrepareOrdinaryScaleFreshFixturesForTest(ctx, view.source, view.witness, initial, st.prior, x.f.device.signer, reqs, nexttrust.CandidateCreationBudget(x.f.budget))
	if e != nil || len(plans) != 2 {
		t.Fatal("source", e)
	}
	locs := ordinarySource(t, st, []nexttrust.CandidateFixtureBundle{plans[0].Bundle, plans[1].Bundle}, []nexttrust.CandidateFixtureLocator{plans[0].Locator, plans[1].Locator})
	delta := st.delta(t, x.host)
	b := x.f.budget.Fixture
	before := x.r.publicationCounts()
	plan, e := nextrepo.PrepareCandidateScaleOrdinaryCut(ctx, delta, initial, st.prior, locs, x.f.device.signer, x.f.budget)
	if e != nil || plan == nil {
		t.Fatal("author", e)
	}
	retained := maps.Clone(st.owners)
	for _, raw := range plan.Bundles[0].Objects {
		delete(retained, nextwire.ObjectID(sha256.Sum256(raw)))
	}
	ready, e := nexttrust.PrepareCandidateScaleOrdinaryIssuance(ctx, delta, initial, st.prior, locs, plan, retained, b, 16<<20)
	if e != nil || ready == nil || before != x.r.publicationCounts() {
		t.Fatal("pending verification", e)
	}
	raw, e := ready.Wire()
	if e != nil || bytes.Contains(raw, values[0]) || bytes.Contains(raw, values[1]) || bytes.Contains(raw, []byte(reqs[0].Metadata.Name)) {
		t.Fatal("pending contains plaintext", e)
	}
	decoded, e := nexttrust.DecodeCandidateIssuance(raw, 16<<20)
	if e != nil || decoded == nil {
		t.Fatal("decode", e)
	}
	reversed := []nexttrust.CandidateFixtureLocator{locs[1], locs[0]}
	equivalent, e := nexttrust.VerifyRecoveredCandidateScaleOrdinaryIssuance(ctx, delta, initial, st.prior, reversed, decoded, retained, b)
	if e != nil || equivalent == nil {
		t.Fatal("same set reordered", e)
	}
	otherWire, e := equivalent.Wire()
	if e != nil || !bytes.Equal(otherWire, raw) {
		t.Fatal("pending bytes changed", e)
	}
	for _, bad := range [][]nexttrust.CandidateFixtureLocator{locs[:1], {locs[0], locs[0]}, append(slices.Clone(locs), x.f.creation.Locator)} {
		if p, e := nexttrust.VerifyRecoveredCandidateScaleOrdinaryIssuance(ctx, delta, initial, st.prior, bad, decoded, retained, b); p != nil || e == nil || before != x.r.publicationCounts() {
			t.Fatal("wrong set accepted or wrote", e)
		}
	}
	// Correctly signed but wrong retention boundary must not stage.
	badPlan, e := nexttrust.IncorrectOrdinaryHorizonForTest(ctx, delta, initial, st.prior, plan, x.f.device.signer, x.f.budget)
	if e != nil {
		t.Fatal(e)
	}
	if p, e := nexttrust.PrepareCandidateScaleOrdinaryIssuance(ctx, delta, initial, st.prior, locs, badPlan, retained, b, 16<<20); p != nil || !errors.Is(e, nexttrust.ErrLink) {
		t.Fatal("bad signed horizon", e)
	}
	priorState, e := st.store.Read(ctx)
	if e != nil {
		t.Fatal(e)
	}
	svc, e := nextissuancelocal.NewMembership(st.store, x.host, testControlRepo, testDataRepo, st.bindings, *st.budget)
	if e != nil {
		t.Fatal(e)
	}
	req := &nextissuancelocal.ScaleOrdinaryContext{Initial: initial, Prior: st.prior, Commits: locs, PriorRoutes: st.routes, Retained: retained, MaxRoutes: st.routeCount() + len(retained)}
	otherMode := &nextissuancelocal.ScaleAdmissionContext{Initial: initial, Prior: st.prior, Admission: firstIn, PriorRoutes: st.routes, Retained: retained, MaxRoutes: req.MaxRoutes}
	if p, e := svc.BeginScaleAdmission(ctx, ready, otherMode, b, 2); p != nil || e == nil || before != x.r.publicationCounts() {
		t.Fatal("v5 begin via v3", e)
	}
	if _, e = st.store.ReadIssuance(ctx); !errors.Is(e, nextpinlocal.ErrNoCandidateIssuance) {
		t.Fatal("wrong mode staged", e)
	}
	x.r.mu.Lock()
	x.r.dropNextBlob = true
	x.r.mu.Unlock()
	if p, e := svc.BeginScaleOrdinary(ctx, ready, req, b, 2); p != nil || e == nil {
		t.Fatal("partial ordinary accepted", e)
	}
	assertCompactPending(t, st.store, priorState, raw)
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
	delta = st.delta(t, x.host)
	_, actualPrior, e := nexttrust.VerifyCandidatePublishedScaleAdmission(ctx, delta, initial, gen, firstIn, &first.Cut, b)
	if e != nil || actualPrior == nil {
		t.Fatal("fresh independently reconstructed prior", e)
	}
	st.prior = nil
	req.Prior = actualPrior
	otherMode.Prior = actualPrior
	svc, e = nextissuancelocal.NewMembership(st.store, x.host, testControlRepo, testDataRepo, st.bindings, *st.budget)
	if e != nil {
		t.Fatal(e)
	}
	writes := x.r.publicationCounts()
	for _, bad := range [][]nexttrust.CandidateFixtureLocator{locs[:1], {locs[0], locs[0]}} {
		wrong := *req
		wrong.Commits = bad
		if p, e := svc.ResumeScaleOrdinary(ctx, &wrong, b, 2); p != nil || e == nil {
			t.Fatal("wrong restart selection", e)
		}
		assertCompactPending(t, st.store, priorState, raw)
	}
	if p, e := svc.ResumeScaleAdmission(ctx, otherMode, b, 2); p != nil || e == nil {
		t.Fatal("v5 resume via v3", e)
	}
	if p, e := svc.ResumeScaleOrdinary(ctx, req, b, 3); p != nil || !errors.Is(e, nexttrust.ErrCandidatePinGeneration) {
		t.Fatal("stale generation accepted", e)
	}
	assertCompactPending(t, st.store, priorState, raw)
	if writes != x.r.publicationCounts() {
		t.Fatal("wrong restart wrote")
	}
	req.Commits = reversed
	m0, b0, _ := x.r.counts()
	done, e := svc.ResumeScaleOrdinary(ctx, req, b, 2)
	if e != nil || done == nil || done.Pin.Value.Sequence != 2 || done.Pin.LocalGeneration != 3 || done.Pin.Value.Anchor != plan.Cut.Anchor.Owner {
		t.Fatal("correct signer-less resume", e)
	}
	m1, b1, _ := x.r.counts()
	end := x.r.publicationCounts()
	t.Logf("actual v5 ordinary exact retry GET%d/%d HEAD%d POST%d blobPUT%d manifestPUT%d pending wire bytes%d", m1-m0, b1-b0, end.heads-writes.heads, end.posts-writes.posts, end.blobPuts-writes.blobPuts, end.manifestPuts-writes.manifestPuts, len(raw))
	if _, e = st.store.ReadIssuance(ctx); !errors.Is(e, nextpinlocal.ErrNoCandidateIssuance) {
		t.Fatal("outbox retained", e)
	}
	// Lost caller response after local commit: exact same prepared bytes
	// with current generation recheck actual roots without any remote write.
	again, e := svc.BeginScaleOrdinary(ctx, ready, req, b, 3)
	if e != nil || again == nil || again.Pin.Value != done.Pin.Value || again.Pin.LocalGeneration != done.Pin.LocalGeneration || x.r.publicationCounts() != end {
		t.Fatal("already next read-only exact recovery", e)
	}
	if !done.Receipt.IsScaleOrdinary() || !nexttrust.MatchesCandidateIssuance(decoded, done.Receipt) {
		t.Fatal("wrong proof mode or exact matching receipt")
	}
	legacy, e := nexttrust.ReencodeOrdinaryAsScaleAdmissionForTest(decoded, 16<<20)
	if e != nil || legacy == nil || legacy.IsScaleOrdinary() || nexttrust.MatchesCandidateIssuance(legacy, done.Receipt) {
		t.Fatal("ordinary proof matched v3 exact same roots", e)
	}
	ordinaryRejectedCheckpointModes(t, ready, done.Receipt)
	st.prior, e = done.Receipt.ScaleAuthority()
	if e != nil {
		t.Fatal(e)
	}
	st.appendCut(t, plan, retained)
	x.f.budget.Fixture.Material.MaxRequests = 3
	versions := []nextwire.VersionID{plans[0].Version, plans[1].Version}
	page := ordinaryInspect(t, st, versions, values)
	ordinaryCheckSourceIDs(t, page, locs, []uint64{1, 1})
	if len(page.Live) != 3 || page.HistoryPages != 2 || page.Generation != 2 || page.Horizon != initial.Anchor.Owner {
		t.Fatal("ordinary exact final state", page)
	}
}
