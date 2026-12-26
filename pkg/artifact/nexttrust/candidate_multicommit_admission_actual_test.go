package nexttrust_test

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"maps"
	"slices"
	"testing"

	"github.com/enbu-net/enbu/pkg/artifact/nextfixtureoci"
	"github.com/enbu-net/enbu/pkg/artifact/nextissuancelocal"
	"github.com/enbu-net/enbu/pkg/artifact/nextpinlocal"
	"github.com/enbu-net/enbu/pkg/artifact/nextrepo"
	"github.com/enbu-net/enbu/pkg/artifact/nexttrust"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
)

func TestCandidateScaleMultiCommitAdmissionActualMaterialHistoryRestart(t *testing.T) {
	t.Parallel()
	st := newPublicPositionalSeries(t)
	x := st.x
	ctx := t.Context()
	initial := &x.f.input.Initial
	firstIn := st.newJoin(t, 1)
	first := st.step(t, firstIn)
	// Explicit fixture budgets for THREE live values/two blob roots,
	// not a default or protocol cap change.
	x.f.budget.MaxChunks = 4
	x.f.budget.Fixture.Material.MaxRequests = 4
	x.f.budget.Fixture.Material.MaxChunks = 6
	b := x.f.budget.Fixture
	dataB := make([]byte, int(nextwire.MaterialChunkBytes)+17)
	for i := range dataB {
		dataB[i] = byte(i % 251)
	}
	dataC := bytes.Repeat([]byte{0xa5, 0x52, 0xcc}, 2731)
	makeReq := func(name string, data []byte, blob bool) nexttrust.CandidateCreationInput {
		return nexttrust.CandidateCreationInput{Metadata: nextwire.Metadata{Name: name, MediaType: "application/octet-stream", Merge: nextwire.MergeOpaque, Tags: []string{}, Annotations: map[string]string{}}, Data: data, Blob: blob}
	}
	reqs := []nexttrust.CandidateCreationInput{makeReq("synthetic overwritten A", []byte("synthetic M1 A content"), false), makeReq("synthetic B", dataB, true), makeReq("synthetic C", dataC, true), makeReq("synthetic winner A", []byte("synthetic M3 A content"), false)}
	view := makeHistoricalLateFixtureView(t, st)
	writes := x.r.publicationCounts()
	plans, e := nexttrust.PrepareMultiScaleDirectFixturesForTest(ctx, view.source, view.witness, initial, st.prior, x.f.device.signer, x.f.creation.Version, reqs, nexttrust.CandidateCreationBudget(x.f.budget))
	if e != nil || len(plans) != 4 || writes != x.r.publicationCounts() {
		t.Fatal("multi source prepare", e)
	}
	var bundles []nexttrust.CandidateFixtureBundle
	var locs []nexttrust.CandidateFixtureLocator
	for i := range plans {
		bundles = append(bundles, plans[i].Bundle)
		locs = append(locs, plans[i].Locator)
	}
	pub, e := x.pub.Publish(ctx, bundles, locs, st.budget)
	if e != nil || pub == nil {
		t.Fatal(e)
	}
	st.bindings = append(st.bindings, pub.Bindings...)
	// Retain actual newly admitted recipient identity explicitly; no
	// production authority ever receives a member's private key.
	d, pair := fixtureDeviceSeed(t, 122)
	j, e := nextrepo.PrepareCandidateJoinRequest(ctx, &nexttrust.CandidateJoinAuthority{Genesis: initial.Genesis, Grant: initial.Grant.Owner, RootWire: x.f.bundles[0].Objects[0], GrantWire: x.f.bundles[1].Objects[0], AuthorityCard: x.f.bundles[1].Objects[1]}, d.signer, pair.PublicKey, "multi actual reader", b)
	if e != nil {
		t.Fatal(e)
	}
	pub, e = x.pub.Publish(ctx, []nexttrust.CandidateFixtureBundle{j.Bundle}, []nexttrust.CandidateFixtureLocator{j.Locator}, st.budget)
	if e != nil || pub == nil {
		t.Fatal(e)
	}
	st.bindings = append(st.bindings, pub.Bindings...)
	input := &nexttrust.CandidateScaleAdmissionInput{Approval: nexttrust.CandidateReaderApproval{Join: j.Locator, ExpectedDevice: j.Device, ExpectedNonce: j.Nonce, Name: "multi actual reader"}, Slot: 2, Person: nextwire.PersonID{122}, Commits: []nexttrust.CandidateFixtureLocator{plans[2].Locator, plans[1].Locator, plans[0].Locator}}
	delta := st.delta(t, x.host)
	assertNoPending := func() {
		t.Helper()
		state, e := st.store.Read(ctx)
		if e != nil || state == nil || state.Value.Sequence != 1 || state.Value.Anchor != first.Cut.Anchor.Owner || state.LocalGeneration != 2 {
			t.Fatal("prior changed", state, e)
		}
		if _, e = st.store.ReadIssuance(ctx); !errors.Is(e, nextpinlocal.ErrNoCandidateIssuance) {
			t.Fatal(e)
		}
	}
	rejectAuthor := func(reader *nexttrust.CandidateDeltaFixtureReader, in *nexttrust.CandidateScaleAdmissionInput, budget nexttrust.CandidateFirstCutBudget) {
		t.Helper()
		before := x.r.publicationCounts()
		out, e := nextrepo.PrepareCandidateScaleAdmission(ctx, reader, initial, st.prior, in, x.f.device.signer, budget)
		if out != nil || e == nil || before != x.r.publicationCounts() {
			t.Fatal("invalid multi author accepted or wrote", e)
		}
		assertNoPending()
	}
	pending := *input
	pending.Commits = append(slices.Clone(input.Commits), plans[3].Locator)
	rejectAuthor(delta, &pending, x.f.budget)
	duplicate := *input
	duplicate.Commits = append(slices.Clone(input.Commits), plans[0].Locator)
	rejectAuthor(delta, &duplicate, x.f.budget)
	wrongEpoch := *input
	wrongEpoch.Commits = append(slices.Clone(input.Commits), x.f.creation.Locator)
	rejectAuthor(delta, &wrongEpoch, x.f.budget)
	small := x.f.budget
	small.Fixture.Replay.MaxCommits = 2
	limitM, limitB, _ := x.r.counts()
	rejectAuthor(delta, input, small)
	afterLimitM, afterLimitB, _ := x.r.counts()
	if limitM != afterLimitM || limitB != afterLimitB {
		t.Fatal("over-budget selected count read roots")
	}
	cmp := routeComparison{s: st}
	missing := historicalFixtureManifestPath(t, st.bindings, plans[0].Locator)
	cmp.withDamagedRetainedObject(t, missing, false, func() { rejectAuthor(delta, input, x.f.budget) })
	// The C chunk exists globally through the valid original root.
	// Alternate physically valid root with same exact signed Commit
	// and Changes but missing C descriptor must not fall back to it.
	badBundle := plans[1].Bundle
	badBundle.Objects = slices.Clone(badBundle.Objects[:2])
	_, badLocs, e := nexttrust.BuildCandidateFixtureReader([]nexttrust.CandidateFixtureBundle{badBundle}, nexttrust.CandidateFixtureReaderBudget{MaxRoots: 1, MaxObjects: 8, MaxBytes: 16 << 20})
	if e != nil {
		t.Fatal(e)
	}
	badPub, e := x.pub.Publish(ctx, []nexttrust.CandidateFixtureBundle{badBundle}, badLocs, st.budget)
	if e != nil || badPub == nil {
		t.Fatal(e)
	}
	badBindings := slices.DeleteFunc(slices.Clone(st.bindings), func(v nexttrust.CandidateOCIRootBinding) bool { return v.Locator == plans[1].Locator })
	badBindings = append(badBindings, badPub.Bindings...)
	badReader, e := nextfixtureoci.NewLocalReader(x.host, testControlRepo, testDataRepo, badBindings, st.budget.Roots)
	if e != nil {
		t.Fatal(e)
	}
	badDelta, e := nexttrust.NewCandidateDeltaFixtureReader(badReader, st.routes, st.routeCount())
	if e != nil {
		t.Fatal(e)
	}
	badInput := *input
	badInput.Commits = slices.Clone(input.Commits)
	badInput.Commits[1] = badLocs[0]
	rejectAuthor(badDelta, &badInput, x.f.budget)
	// Actual valid preparation and independent exact pending readback.
	before := x.r.publicationCounts()
	m0, b0, _ := x.r.counts()
	plan, e := nextrepo.PrepareCandidateScaleAdmission(ctx, delta, initial, st.prior, input, x.f.device.signer, x.f.budget)
	if e != nil || plan == nil || before != x.r.publicationCounts() {
		t.Fatal("multi actual author", e)
	}
	retained := maps.Clone(st.owners)
	for _, raw := range plan.Bundles[0].Objects {
		delete(retained, nextwire.ObjectID(sha256.Sum256(raw)))
	}
	authorM, authorB, _ := x.r.counts()
	badHistory, e := nexttrust.IncorrectMultiScaleHistoryForTest(ctx, delta, initial, st.prior, plan, retained, x.f.device.signer, x.f.budget)
	if e != nil || badHistory == nil || !bytes.Equal(badHistory.Bundles[1].Objects[0], plan.Bundles[1].Objects[0]) || !bytes.Equal(badHistory.Bundles[2].Objects[0], plan.Bundles[2].Objects[0]) {
		t.Fatal("exact bad history fixture", e)
	}
	if rejected, e := nexttrust.PrepareCandidateScaleAdmissionIssuance(ctx, delta, initial, st.prior, input, badHistory, retained, b, 16<<20); rejected != nil || !errors.Is(e, nexttrust.ErrCandidateHistoryMismatch) || before != x.r.publicationCounts() {
		t.Fatal("signed wrong history accepted or wrote", e)
	}
	assertNoPending()

	pendingM, pendingB, _ := x.r.counts()
	ready, e := nexttrust.PrepareCandidateScaleAdmissionIssuance(ctx, delta, initial, st.prior, input, plan, retained, b, 16<<20)
	if e != nil || ready == nil || before != x.r.publicationCounts() {
		t.Fatal("multi pending verification", e)
	}
	m1, b1, _ := x.r.counts()
	t.Logf("actual multi roots author GET%d/%d, independent pending GET%d/%d, bad-history negative GET%d/%d, snapshot objects%d", authorM-m0, authorB-b0, m1-pendingM, b1-pendingB, pendingM-authorM, pendingB-authorB, len(plan.Bundles[1].Objects))
	// Exact new Snapshot root holds both introducing sets of chunk
	// ciphertext, not copies from unrelated root or re-encrypted data.
	for _, idx := range []int{0, 1} {
		for _, raw := range plans[idx].Bundle.Objects[2:] {
			found := false
			for _, stored := range plan.Bundles[1].Objects {
				found = found || bytes.Equal(raw, stored)
			}
			if !found {
				t.Fatal("missing exact live chunk from introducing root", idx)
			}
		}
	}
	priorState, e := st.store.Read(ctx)
	if e != nil {
		t.Fatal(e)
	}
	wire, e := ready.Wire()
	if e != nil || bytes.Contains(wire, reqs[0].Data) || bytes.Contains(wire, reqs[3].Data) || bytes.Contains(wire, []byte(input.Approval.Name)) {
		t.Fatal("invalid encrypted pending", e)
	}
	req := &nextissuancelocal.ScaleAdmissionContext{Initial: initial, Prior: st.prior, Admission: input, PriorRoutes: st.routes, Retained: retained, MaxRoutes: st.routeCount() + len(retained)}
	svc, e := nextissuancelocal.NewMembership(st.store, x.host, testControlRepo, testDataRepo, st.bindings, *st.budget)
	if e != nil {
		t.Fatal(e)
	}
	x.r.mu.Lock()
	x.r.dropNextBlob = true
	x.r.mu.Unlock()
	if got, e := svc.BeginScaleAdmission(ctx, ready, req, b, 2); got != nil || e == nil {
		t.Fatal("partial publication accepted", e)
	}
	assertCompactPending(t, st.store, priorState, wire)
	if e = st.store.Close(); e != nil {
		t.Fatal(e)
	}
	st.store, e = nextpinlocal.Open(st.dir)
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { _ = st.store.Close() })
	// Fresh actual genesis + previous publication proof; no reuse of
	// old authority receipt or signer for recovering current issuance.
	fresh, e := nextfixtureoci.NewLocalReader(x.host, testControlRepo, testDataRepo, st.bindings, st.budget.Roots)
	if e != nil {
		t.Fatal(e)
	}
	gen, e := nexttrust.VerifyCandidateScaleGenesisAuthority(ctx, fresh, initial, &x.f.input.InitialCoverage, b)
	if e != nil {
		t.Fatal(e)
	}
	delta = st.delta(t, x.host)
	_, prior, e := nexttrust.VerifyCandidatePublishedScaleAdmission(ctx, delta, initial, gen, firstIn, &first.Cut, b)
	if e != nil || prior == nil {
		t.Fatal("fresh prior", e)
	}
	req.Prior = prior
	st.prior = nil
	svc, e = nextissuancelocal.NewMembership(st.store, x.host, testControlRepo, testDataRepo, st.bindings, *st.budget)
	if e != nil {
		t.Fatal(e)
	}
	oldWrites := x.r.publicationCounts()
	wrong := *req
	omitted := *input
	omitted.Commits = slices.Clone(input.Commits[1:])
	wrong.Admission = &omitted
	if got, e := svc.ResumeScaleAdmission(ctx, &wrong, b, 2); got != nil || e == nil {
		t.Fatal("wrong pending selected set accepted", e)
	}
	assertCompactPending(t, st.store, priorState, wire)
	if x.r.publicationCounts() != oldWrites {
		t.Fatal("wrong selection wrote")
	}
	resumeM, resumeB, _ := x.r.counts()
	resumeWrites := x.r.publicationCounts()
	done, e := svc.ResumeScaleAdmission(ctx, req, b, 2)
	if e != nil || done == nil || done.Pin.Value.Sequence != 2 || done.Pin.LocalGeneration != 3 || done.Pin.Value.Anchor != plan.Cut.Anchor.Owner {
		t.Fatal("actual recovery", done, e)
	}
	endResumeM, endResumeB, _ := x.r.counts()
	endResumeWrites := x.r.publicationCounts()
	t.Logf("actual correct interrupted resume GET%d/%d HEAD%d POST%d blobPUT%d manifestPUT%d", endResumeM-resumeM, endResumeB-resumeB, endResumeWrites.heads-resumeWrites.heads, endResumeWrites.posts-resumeWrites.posts, endResumeWrites.blobPuts-resumeWrites.blobPuts, endResumeWrites.manifestPuts-resumeWrites.manifestPuts)
	st.prior, e = done.Receipt.ScaleAuthority()
	if e != nil {
		t.Fatal(e)
	}
	if _, e = st.store.ReadIssuance(ctx); !errors.Is(e, nextpinlocal.ErrNoCandidateIssuance) {
		t.Fatal(e)
	}
	st.appendCut(t, plan, retained)
	view = makeHistoricalLateFixtureView(t, st)
	finalWrites := x.r.publicationCounts()
	history, e := nexttrust.InspectMultiScaleCutHistoryForTest(ctx, view.source, view.witness, initial, st.prior, b)
	if e != nil || history == nil || history.Pages != 2 || history.Sequence != 2 || history.Under != first.Cut.Anchor.Owner || history.Omitted != 0 || len(history.Covered) != 3 || len(history.Groups) != 3 {
		t.Fatal("history/coverage", history, e)
	}
	want := map[nextwire.StatementID][]nexttrust.MultiScaleHistoryEditForTest{
		plans[0].Locator.Owner.Statement: {{Artifact: plans[0].Versions[0].Artifact, Operation: "set"}, {Artifact: plans[0].Versions[1].Artifact, Operation: "set"}},
		plans[1].Locator.Owner.Statement: {{Artifact: plans[1].Versions[0].Artifact, Operation: "delete"}, {Artifact: plans[1].Versions[1].Artifact, Operation: "set"}},
		plans[2].Locator.Owner.Statement: {{Artifact: plans[2].Versions[0].Artifact, Operation: "set"}},
	}
	for i, g := range history.Groups {
		if g.Author != x.f.device.id || g.EditCount != uint64(len(want[g.Commit])) || !slices.Equal(g.Edits, want[g.Commit]) || !slices.Contains(history.Covered, g.Commit) || i > 0 && bytes.Compare(history.Groups[i-1].Commit[:], g.Commit[:]) >= 0 {
			t.Fatal("exact ordered group", g)
		}
	}
	public := *initial
	public.Identity = nil
	versions := []nextwire.VersionID{plans[0].Versions[1], plans[1].Versions[1], plans[2].Versions[0]}
	recipient, e := nexttrust.InspectMultiScaleRecipientForTest(ctx, view.source, &public, st.prior, d.id, pair.Identity, versions, b)
	if e != nil || recipient == nil || len(recipient.Live) != 3 || len(recipient.Tombstones) != 1 || recipient.Tombstones[0] != plans[1].Versions[0] || !recipient.HistoryPageDenied || !slices.Contains(recipient.Live, plans[2].Versions[0]) || len(recipient.Material) != 3 {
		t.Fatal("recipient", recipient, e)
	}
	for i, material := range recipient.Material {
		data := reqs[i+1].Data
		if material.Version != versions[i] || material.Digest != nextwire.Digest(sha256.Sum256(data)) || material.VerifiedBytes != uint64(len(data)) || material.FetchedChunks != uint64(2-i) || !slices.Contains(recipient.Live, versions[i]) {
			t.Fatal("full recipient material", material)
		}
	}
	after, e := st.store.Read(ctx)
	if e != nil || after == nil || after.Value != done.Pin.Value || after.LocalGeneration != done.Pin.LocalGeneration || x.r.publicationCounts() != finalWrites {
		t.Fatal("recipient/history observation mutated", e)
	}
	if _, e = st.store.ReadIssuance(ctx); !errors.Is(e, nextpinlocal.ErrNoCandidateIssuance) {
		t.Fatal(e)
	}

	t.Logf("actual multi cut: coverage%d, one new grouped page %d groups/5 edits, %d live/1 tombstone, all three live materials verified (two distinct blob roots), new reader old audience page denied", len(history.Covered), len(history.Groups), len(recipient.Live))
}
