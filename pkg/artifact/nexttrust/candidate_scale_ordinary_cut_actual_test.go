package nexttrust_test

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"maps"
	"slices"
	"testing"

	"github.com/enbu-net/enbu/pkg/artifact/nextfixtureoci"
	"github.com/enbu-net/enbu/pkg/artifact/nextpinlocal"
	"github.com/enbu-net/enbu/pkg/artifact/nextrepo"
	"github.com/enbu-net/enbu/pkg/artifact/nexttrust"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
)

func ordinarySource(t *testing.T, st *publicPositionalSeries, bundles []nexttrust.CandidateFixtureBundle, locs []nexttrust.CandidateFixtureLocator) []nexttrust.CandidateFixtureLocator {
	t.Helper()
	p, e := st.x.pub.Publish(t.Context(), bundles, locs, st.budget)
	if e != nil || p == nil {
		t.Fatal("source", e)
	}
	st.bindings = append(st.bindings, p.Bindings...)
	return locs
}

func ordinaryPlanReader(t *testing.T, st *publicPositionalSeries, plan *nexttrust.CandidateCutPlan, publish int) (*nexttrust.CandidateDeltaFixtureReader, map[nextwire.ObjectID]nexttrust.CandidateFixtureLocator) {
	t.Helper()
	locs := []nexttrust.CandidateFixtureLocator{plan.Cut.Anchor, plan.Cut.Snapshot, plan.Cut.Coverage}
	if publish > 0 {
		p, e := st.x.pub.Publish(t.Context(), plan.Bundles[:publish], locs[:publish], st.budget)
		if e != nil || p == nil {
			t.Fatal("publish", e)
		}
	}
	bindings := slices.Clone(st.bindings)
	for i := range locs {
		root, e := nexttrust.EncodeCandidateOCIFixtureRoot(&plan.Bundles[i], &locs[i], st.budget.Roots)
		if e != nil {
			t.Fatal(e)
		}
		bindings = append(bindings, root.Binding)
	}
	retained := maps.Clone(st.owners)
	for _, raw := range plan.Bundles[0].Objects {
		delete(retained, nextwire.ObjectID(sha256.Sum256(raw)))
	}
	routes := append(slices.Clone(st.routes), nexttrust.CandidateDeltaControlBinding{Full: plan.Cut.Anchor, Owned: plan.Cut.Anchor, Retained: retained})
	r, e := nextfixtureoci.NewLocalReader(st.x.host, testControlRepo, testDataRepo, bindings, st.budget.Roots)
	if e != nil {
		t.Fatal(e)
	}
	delta, e := nexttrust.NewCandidateDeltaFixtureReader(r, routes, st.routeCount()+len(retained))
	if e != nil {
		t.Fatal(e)
	}
	return delta, retained
}

func ordinaryVerify(t *testing.T, st *publicPositionalSeries, plan *nexttrust.CandidateCutPlan, locs []nexttrust.CandidateFixtureLocator) {
	t.Helper()
	x := st.x
	delta, retained := ordinaryPlanReader(t, st, plan, len(plan.Bundles))
	m0, b0, _ := x.r.counts()
	pin, authority, e := nexttrust.VerifyCandidatePublishedScaleOrdinaryCut(t.Context(), delta, &x.f.input.Initial, st.prior, locs, &plan.Cut, x.f.budget.Fixture)
	if e != nil || pin == nil || authority == nil {
		t.Fatal("independent ordinary readback", e)
	}
	v, e := authority.Value()
	if e != nil || v.Anchor != plan.Cut.Anchor.Owner || len(plan.Bundles[0].Objects) != 1 {
		t.Fatal(v, e)
	}
	m1, b1, _ := x.r.counts()
	t.Logf("ordinary seq%d independent GET%d/%d, exact new control objects%d", v.Sequence, m1-m0, b1-b0, len(plan.Bundles[0].Objects))
	st.prior = authority
	st.appendCut(t, plan, retained)
}

func ordinaryInspect(t *testing.T, st *publicPositionalSeries, versions []nextwire.VersionID, data [][]byte) *nexttrust.OrdinaryScalePageForTest {
	t.Helper()
	view := makeHistoricalLateFixtureView(t, st)
	out, e := nexttrust.InspectOrdinaryScalePageForTest(t.Context(), view.source, view.witness, &st.x.f.input.Initial, st.prior, versions, st.x.f.budget.Fixture)
	if e != nil || out == nil || len(out.Material) != len(data) {
		t.Fatal("independent ordinary content", e)
	}
	for i, m := range out.Material {
		if m.Version != versions[i] || m.VerifiedBytes != uint64(len(data[i])) || m.Digest != nextwire.Digest(sha256.Sum256(data[i])) {
			t.Fatal("wrong content", i)
		}
	}
	return out
}

// Independently check the exact covered IDs and complete observed history
// group counts against the actual signed source locators, not just lengths.
func ordinaryCheckSourceIDs(t *testing.T, out *nexttrust.OrdinaryScalePageForTest, locs []nexttrust.CandidateFixtureLocator, edits []uint64) {
	t.Helper()
	want := make(map[nextwire.StatementID]uint64, len(locs))
	for i, loc := range locs {
		want[loc.Owner.Statement] = edits[i]
	}
	if !maps.Equal(want, out.GroupEdits) || len(out.Covered) != len(want) {
		t.Fatal("history/coverage IDs", out.GroupEdits, out.Covered)
	}
	for _, id := range out.Covered {
		if _, ok := want[id]; !ok {
			t.Fatal("unexpected covered commit", id)
		}
	}
	got := make(map[nextwire.StatementID]bool, len(out.Covered))
	for _, id := range out.Covered {
		if got[id] {
			t.Fatal("duplicate covered commit")
		}
		got[id] = true
	}
}
func ordinaryCheckCiphertext(t *testing.T, to *nexttrust.CandidateCutPlan, chunks [][]byte) {
	t.Helper()
	for _, raw := range chunks {
		if !slices.ContainsFunc(to.Bundles[1].Objects, func(stored []byte) bool { return bytes.Equal(stored, raw) }) {
			t.Fatal("exact retained ciphertext absent from new own Snapshot")
		}
	}
}

func TestCandidateScaleOrdinaryCutActualRepeatedOpaque(t *testing.T) {
	t.Parallel()
	st := newPublicPositionalSeries(t)
	x := st.x
	ctx := t.Context()
	initial := &x.f.input.Initial
	// Create first actual reader with a distinct synthetic identity
	// retained only in this test; the author never receives its private key.
	d, pair := fixtureDeviceSeed(t, 203)
	j, e := nextrepo.PrepareCandidateJoinRequest(ctx, &nexttrust.CandidateJoinAuthority{Genesis: initial.Genesis, Grant: initial.Grant.Owner, RootWire: x.f.bundles[0].Objects[0], GrantWire: x.f.bundles[1].Objects[0], AuthorityCard: x.f.bundles[1].Objects[1]}, d.signer, pair.PublicKey, "ordinary continuing reader", x.f.budget.Fixture)
	if e != nil {
		t.Fatal(e)
	}
	ordinarySource(t, st, []nexttrust.CandidateFixtureBundle{j.Bundle}, []nexttrust.CandidateFixtureLocator{j.Locator})
	firstIn := *st.newJoin(t, 1)
	firstIn.Approval = nexttrust.CandidateReaderApproval{Join: j.Locator, ExpectedDevice: j.Device, ExpectedNonce: j.Nonce, Name: "ordinary continuing reader"}
	firstIn.Person = nextwire.PersonID{203}
	first := st.step(t, &firstIn)
	x.f.budget.MaxChunks = 4
	x.f.budget.Fixture.Material.MaxRequests = 8
	x.f.budget.Fixture.Material.MaxChunks = 8
	dataB := bytes.Repeat([]byte{0xa2}, int(nextwire.MaterialChunkBytes)+17)
	dataC := bytes.Repeat([]byte{0xa5, 0x52, 0xcc}, 2731)
	makeReq := func(name string, data []byte, blob bool) nexttrust.CandidateCreationInput {
		return nexttrust.CandidateCreationInput{Metadata: nextwire.Metadata{Name: name, MediaType: "application/octet-stream", Merge: nextwire.MergeOpaque, Tags: []string{}, Annotations: map[string]string{}}, Data: data, Blob: blob}
	}
	dataA := []byte("ordinary winner A")
	reqs := []nexttrust.CandidateCreationInput{makeReq("overwritten A", []byte("old A"), false), makeReq("ordinary B", dataB, true), makeReq("ordinary C", dataC, true), makeReq("winner A", dataA, false)}
	view := makeHistoricalLateFixtureView(t, st)
	plans, e := nexttrust.PrepareMultiScaleDirectFixturesForTest(ctx, view.source, view.witness, initial, st.prior, x.f.device.signer, x.f.creation.Version, reqs, nexttrust.CandidateCreationBudget(x.f.budget))
	if e != nil || len(plans) != 4 {
		t.Fatal("source author", e)
	}
	bundles := make([]nexttrust.CandidateFixtureBundle, len(plans))
	locs := make([]nexttrust.CandidateFixtureLocator, len(plans))
	for i, p := range plans {
		bundles[i], locs[i] = p.Bundle, p.Locator
	}
	ordinarySource(t, st, bundles, locs)
	selected := []nexttrust.CandidateFixtureLocator{locs[2], locs[1], locs[0]}
	delta := st.delta(t, x.host)
	before := x.r.publicationCounts()
	reject := func(l []nexttrust.CandidateFixtureLocator, b nexttrust.CandidateFirstCutBudget) {
		t.Helper()
		p, e := nextrepo.PrepareCandidateScaleOrdinaryCut(ctx, delta, initial, st.prior, l, x.f.device.signer, b)
		if p != nil || e == nil || x.r.publicationCounts() != before {
			t.Fatal("invalid ordinary author", e)
		}
	}
	reject(append(slices.Clone(selected), locs[3]), x.f.budget)
	reject(append(slices.Clone(selected), locs[0]), x.f.budget)
	reject(append(slices.Clone(selected), x.f.creation.Locator), x.f.budget)
	small := x.f.budget
	small.Fixture.Replay.MaxCommits = 2
	m0, b0, _ := x.r.counts()
	reject(selected, small)
	m1, b1, _ := x.r.counts()
	if m0 != m1 || b0 != b1 {
		t.Fatal("before-budget read")
	}
	plan, e := nextrepo.PrepareCandidateScaleOrdinaryCut(ctx, delta, initial, st.prior, selected, x.f.device.signer, x.f.budget)
	if e != nil || plan == nil || before != x.r.publicationCounts() {
		t.Fatal("ordinary prepare", e)
	}
	aM, aB, _ := x.r.counts()
	t.Logf("ordinary author GET%d/%d, snapshot objects%d", aM-m1, aB-b1, len(plan.Bundles[1].Objects))
	missing, _ := ordinaryPlanReader(t, st, plan, 1)
	if pin, auth, e := nexttrust.VerifyCandidatePublishedScaleOrdinaryCut(ctx, missing, initial, st.prior, selected, &plan.Cut, x.f.budget.Fixture); pin != nil || auth != nil || e == nil {
		t.Fatal("unpublished data accepted", e)
	}
	bad, e := nexttrust.IncorrectOrdinaryHorizonForTest(ctx, delta, initial, st.prior, plan, x.f.device.signer, x.f.budget)
	if e != nil || bad == nil {
		t.Fatal("bad horizon fixture", e)
	}
	badReader, _ := ordinaryPlanReader(t, st, bad, len(bad.Bundles))
	if pin, auth, e := nexttrust.VerifyCandidatePublishedScaleOrdinaryCut(ctx, badReader, initial, st.prior, selected, &bad.Cut, x.f.budget.Fixture); pin != nil || auth != nil || !errors.Is(e, nexttrust.ErrLink) {
		t.Fatal("advanced horizon accepted", e)
	}
	ordinaryCheckCiphertext(t, plan, plans[0].Bundle.Objects[2:])
	ordinaryCheckCiphertext(t, plan, plans[1].Bundle.Objects[2:])
	ordinaryVerify(t, st, plan, selected)
	versions := []nextwire.VersionID{plans[2].Versions[0], plans[0].Versions[1], plans[1].Versions[1]}
	// M1.Version is B, M2.Version is C, M3.Version is A.
	values := [][]byte{dataA, dataB, dataC}
	page := ordinaryInspect(t, st, versions, values)
	if page.Horizon != initial.Anchor.Owner || page.Generation != 2 || page.HistoryPages != 2 || len(page.Covered) != 3 || len(page.Live) != 3 || len(page.Tombstones) != 1 || page.Groups != 3 || page.PreviousAudience != nil {
		t.Fatal("first ordinary projection", page)
	}
	ordinaryCheckSourceIDs(t, page, selected, []uint64{1, 2, 2})
	if page.Tombstones[0] != plans[1].Versions[0] {
		t.Fatal("wrong tombstone")
	}
	view = makeHistoricalLateFixtureView(t, st)
	fresh, e := nexttrust.PrepareOrdinaryScaleFreshFixturesForTest(ctx, view.source, view.witness, initial, st.prior, x.f.device.signer, []nexttrust.CandidateCreationInput{makeReq("ordinary D", []byte("D"), false), makeReq("ordinary E", []byte("E"), false)}, nexttrust.CandidateCreationBudget(x.f.budget))
	if e != nil || len(fresh) != 2 {
		t.Fatal("next source", e)
	}
	locs = ordinarySource(t, st, []nexttrust.CandidateFixtureBundle{fresh[0].Bundle, fresh[1].Bundle}, []nexttrust.CandidateFixtureLocator{fresh[0].Locator, fresh[1].Locator})
	before = x.r.publicationCounts()
	plan2, e := nextrepo.PrepareCandidateScaleOrdinaryCut(ctx, st.delta(t, x.host), initial, st.prior, locs, x.f.device.signer, x.f.budget)
	if e != nil || plan2 == nil || before != x.r.publicationCounts() {
		t.Fatal("second ordinary prepare", e)
	}
	ordinaryCheckCiphertext(t, plan2, plans[0].Bundle.Objects[2:])
	ordinaryCheckCiphertext(t, plan2, plans[1].Bundle.Objects[2:])
	ordinaryVerify(t, st, plan2, locs)
	versions = append(versions, fresh[0].Version, fresh[1].Version)
	values = append(values, []byte("D"), []byte("E"))
	second := ordinaryInspect(t, st, versions, values)
	if second.Horizon != page.Horizon || second.Generation != page.Generation || second.HistoryPages != 3 || len(second.Covered) != 2 || len(second.Live) != 5 || len(second.Tombstones) != 1 || second.Tombstones[0] != page.Tombstones[0] || second.Groups != 2 || second.PreviousAudience == nil || *second.PreviousAudience != page.Page {
		t.Fatal("second ordinary projection", second)
	}
	ordinaryCheckSourceIDs(t, second, locs, []uint64{1, 1})
	public := *initial
	public.Identity = nil
	view = makeHistoricalLateFixtureView(t, st)
	writes := x.r.publicationCounts()
	recipient, e := nexttrust.InspectOrdinaryScaleRecipientForTest(ctx, view.source, &public, st.prior, d.id, pair.Identity, versions, x.f.budget.Fixture)
	if e != nil || recipient == nil || recipient.HistoryPageDenied || recipient.HistorySameAudienceGroups != 2 || !slices.Equal(recipient.Live, second.Live) || !slices.Equal(recipient.Tombstones, second.Tombstones) || len(recipient.Material) != len(second.Material) {
		t.Fatal("continuing recipient", e)
	}
	for i, m := range recipient.Material {
		if m != second.Material[i] {
			t.Fatal("recipient material mismatch", i)
		}
	}
	if x.r.publicationCounts() != writes {
		t.Fatal("recipient wrote")
	}
	state, e := st.store.Read(ctx)
	if e != nil || state == nil || state.Value.Anchor != first.Cut.Anchor.Owner || state.Value.Sequence != 1 || state.LocalGeneration != 2 {
		t.Fatal("local pin modified", e)
	}
	if _, e = st.store.ReadIssuance(ctx); !errors.Is(e, nextpinlocal.ErrNoCandidateIssuance) {
		t.Fatal("local outbox modified", e)
	}
}
