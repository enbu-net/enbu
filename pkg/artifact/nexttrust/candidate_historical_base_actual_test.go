package nexttrust_test

import (
	"bytes"
	"errors"
	"testing"

	"github.com/enbu-net/enbu/pkg/artifact/nextpinlocal"
	"github.com/enbu-net/enbu/pkg/artifact/nexttrust"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
)

func TestHistoricalDirectSourceBaseExactRetainedWitness(t *testing.T) {
	t.Parallel()
	st := newPublicPositionalSeries(t)
	x := st.x
	initial := &x.f.input.Initial
	b := x.f.budget.Fixture
	base := x.f.creation.Version
	plan1 := st.step(t, st.newJoin(t, 1))
	sourceAnchor := plan1.Cut.Anchor.Owner
	view := makeHistoricalLateFixtureView(t, st)
	reqs := []nexttrust.CandidateCreationInput{
		{Metadata: nextwire.Metadata{Name: "synthetic winner", MediaType: "text/plain", Merge: nextwire.MergeOpaque, Tags: []string{}, Annotations: map[string]string{}}, Data: []byte("synthetic winner value")},
		{Metadata: nextwire.Metadata{Name: "synthetic withheld", MediaType: "text/plain", Merge: nextwire.MergeOpaque, Tags: []string{}, Annotations: map[string]string{}}, Data: []byte("synthetic offline value")},
	}
	writes := x.r.publicationCounts()
	plans, e := nexttrust.PrepareHistoricalBaseFixturesForTest(t.Context(), view.source, view.witness, initial, st.prior, x.f.device.signer, base, reqs, nexttrust.CandidateCreationBudget(x.f.budget))
	if e != nil || len(plans) != 5 || writes != x.r.publicationCounts() {
		t.Fatal("base fixture", e)
	}
	bundles := make([]nexttrust.CandidateFixtureBundle, 0, len(plans))
	locs := make([]nexttrust.CandidateFixtureLocator, 0, len(plans))
	for i := range plans {
		bundles = append(bundles, plans[i].Bundle)
		locs = append(locs, plans[i].Locator)
	}
	p, e := x.pub.Publish(t.Context(), bundles, locs, st.budget)
	if e != nil || p == nil {
		t.Fatal(e)
	}
	st.bindings = append(st.bindings, p.Bindings...)
	view = makeHistoricalLateFixtureView(t, st)
	observe := func(source nexttrust.CandidateFixtureLocator, witness nexttrust.HistoricalBaseWitnessForTest) (*nexttrust.HistoricalBaseObservationForTest, error) {
		t.Helper()
		old, e := st.store.Read(t.Context())
		if e != nil {
			t.Fatal(e)
		}
		before := x.r.publicationCounts()
		out, err := nexttrust.ObserveHistoricalDirectBaseForTest(t.Context(), view.source, view.witness, initial, st.prior, sourceAnchor, source, witness, b)
		after, e := st.store.Read(t.Context())
		if e != nil || after == nil || *after != *old || x.r.publicationCounts() != before {
			t.Fatal("base observation wrote", e)
		}
		if _, e = st.store.ReadIssuance(t.Context()); !errors.Is(e, nextpinlocal.ErrNoCandidateIssuance) {
			t.Fatal(e)
		}
		return out, err
	}
	check := func(witness nexttrust.HistoricalBaseWitnessForTest, state nexttrust.HistoricalBaseStateForTest) {
		t.Helper()
		m0, b0, _ := x.r.counts()
		out, e := observe(plans[1].Locator, witness)
		if e != nil || out == nil || out.Base != base || out.State != state || !out.ObservedContainsBase || out.ValuePresent != (state != nexttrust.HistoricalBaseUnknownForTest) {
			t.Fatal("base state", out, e)
		}
		m1, b1, _ := x.r.counts()
		t.Logf("signed direct source exact base mode%d->state%d; GET%d/%d", witness.Mode, state, m1-m0, b1-b0)
	}
	current := nexttrust.HistoricalBaseWitnessForTest{Mode: nexttrust.HistoricalBaseCurrentSnapshotForTest, Anchor: sourceAnchor, Root: plan1.Cut.Snapshot}
	check(current, nexttrust.HistoricalBaseKnownCurrentSnapshotForTest)
	in := st.newJoin(t, 2)
	in.Commits = []nexttrust.CandidateFixtureLocator{plans[0].Locator}
	plan2 := st.step(t, in)
	view = makeHistoricalLateFixtureView(t, st)
	status, e := nexttrust.ReadCandidateScaleAuthorityStatus(t.Context(), view.source, initial, st.prior, b)
	if e != nil || status == nil || len(status.Live) != 1 || status.Live[0] != plans[0].Versions[0] || status.Live[0].Artifact != base.Artifact {
		t.Fatal("actual current winner identity", status, e)
	}
	sourceState, e := nexttrust.ObserveHistoricalLateSourceForTest(t.Context(), view.source, view.witness, initial, st.prior, sourceAnchor, plans[1].Locator, []nexttrust.CandidateFixtureLocator{plan2.Cut.Coverage}, b)
	if e != nil || sourceState == nil || !sourceState.SourceAuthenticated || sourceState.Coverage != nexttrust.HistoricalLateUnlistedKnownWindowForTest {
		t.Fatal("actual unlisted old update", sourceState, e)
	}
	current.Anchor = plan2.Cut.Anchor.Owner
	current.Root = plan2.Cut.Snapshot
	check(current, nexttrust.HistoricalBaseUnknownForTest)
	retained := nexttrust.HistoricalBaseWitnessForTest{Mode: nexttrust.HistoricalBaseRetainedSnapshotForTest, Anchor: sourceAnchor, Root: plan1.Cut.Snapshot}
	check(retained, nexttrust.HistoricalBaseKnownRetainedSnapshotForTest)
	covered := nexttrust.HistoricalBaseWitnessForTest{Mode: nexttrust.HistoricalBaseRetainedCoveredCommitForTest, Anchor: initial.Anchor.Owner, Root: x.f.creation.Locator, Coverage: []nexttrust.CandidateFixtureLocator{plan1.Cut.Coverage, plan2.Cut.Coverage}}
	check(covered, nexttrust.HistoricalBaseKnownRetainedCoveredCommitForTest)
	negative, e := observe(plans[2].Locator, covered)
	if e != nil || negative == nil || negative.Base.Commit != base.Commit || negative.Base.Artifact == base.Artifact || negative.State != nexttrust.HistoricalBaseUnknownForTest || negative.ValuePresent {
		t.Fatal("same statement wrong artifact known", negative, e)
	}
	aeadWitness := nexttrust.HistoricalBaseWitnessForTest{Mode: nexttrust.HistoricalBaseRetainedCoveredCommitForTest, Anchor: sourceAnchor, Root: plans[3].Locator, Coverage: covered.Coverage}
	badBase, e := observe(plans[4].Locator, aeadWitness)
	if e == nil || badBase == nil || badBase.Base != plans[3].Versions[0] || badBase.State != nexttrust.HistoricalBaseUnknownForTest || badBase.ValuePresent {
		t.Fatal("exact descriptor signed base with failed AEAD became known", badBase, e)
	}
	t.Log("same statement wrong artifact and exact signed/descriptor-valid wrong-key Changes remain Unknown")

	expectUnknownError := func(witness nexttrust.HistoricalBaseWitnessForTest) {
		t.Helper()
		out, e := observe(plans[1].Locator, witness)
		if e == nil || (out != nil && (out.State != nexttrust.HistoricalBaseUnknownForTest || out.ValuePresent)) {
			t.Fatal("invalid selected witness accepted", out, e)
		}
	}
	missingCoverage := covered
	missingCoverage.Coverage = covered.Coverage[1:]
	expectUnknownError(missingCoverage)
	mixed := retained
	mixed.Root = plan2.Cut.Snapshot
	expectUnknownError(mixed)
	cmp := routeComparison{s: st}
	coveragePath := historicalFixtureManifestPath(t, st.bindings, plan1.Cut.Coverage)
	cmp.withDamagedRetainedObject(t, coveragePath, false, func() {
		expectUnknownError(covered)
		check(retained, nexttrust.HistoricalBaseKnownRetainedSnapshotForTest)
	})
	currentPath := historicalFixtureManifestPath(t, st.bindings, current.Root)
	cmp.withDamagedRetainedObject(t, currentPath, false, func() { expectUnknownError(current) })
	retainedPath := historicalFixtureManifestPath(t, st.bindings, retained.Root)
	cmp.withDamagedRetainedObject(t, retainedPath, false, func() {
		expectUnknownError(retained)
		check(covered, nexttrust.HistoricalBaseKnownRetainedCoveredCommitForTest)
	})
	cmp.withDamagedRetainedObject(t, retainedPath, true, func() { expectUnknownError(retained) })
	basePath := historicalFixtureManifestPath(t, st.bindings, covered.Root)
	cmp.withDamagedRetainedObject(t, basePath, false, func() { expectUnknownError(covered) })
	// Exact physically valid alternate envelope, same statement,
	// but invalid signature. Coverage cannot authenticate it.
	decoded, e := nextwire.DecodeCommit(x.f.creation.Bundle.Objects[0], b.MaxRecordBytes)
	if e != nil {
		t.Fatal(e)
	}
	sig := decoded.Signature
	sig.Value = bytes.Clone(sig.Value)
	sig.Value[len(sig.Value)-1] ^= 1
	if e = nextwire.VerifyStatementSignature(nextwire.CommitStatement, decoded.Body, sig, x.f.device.card, b.MaxRecordBytes); e == nil {
		t.Fatal("signature fixture")
	}
	badWire, badRef, e := nextwire.EncodeCommitEnvelope(decoded.Body, sig, b.MaxRecordBytes)
	if e != nil || badRef.Statement != base.Commit {
		t.Fatal(e)
	}
	badBundle := x.f.creation.Bundle
	badBundle.Owner = badRef
	badBundle.Objects = append([][]byte(nil), badBundle.Objects...)
	badBundle.Objects[0] = badWire
	_, badLocs, e := nexttrust.BuildCandidateFixtureReader([]nexttrust.CandidateFixtureBundle{badBundle}, nexttrust.CandidateFixtureReaderBudget{MaxRoots: 1, MaxObjects: 8, MaxBytes: 16 << 20})
	if e != nil {
		t.Fatal(e)
	}
	p, e = x.pub.Publish(t.Context(), []nexttrust.CandidateFixtureBundle{badBundle}, badLocs, st.budget)
	if e != nil || p == nil {
		t.Fatal(e)
	}
	st.bindings = append(st.bindings, p.Bindings...)
	view = makeHistoricalLateFixtureView(t, st)
	badWitness := covered
	badWitness.Root = badLocs[0]
	expectUnknownError(badWitness)
	// The valid retained source/old Snapshot remain physically present;
	// later horizon excludes them regardless of provider availability.
	plan3 := st.step(t, st.newJoin(t, 3))
	view = makeHistoricalLateFixtureView(t, st)
	covered.Coverage = append(covered.Coverage, plan3.Cut.Coverage)
	check(retained, nexttrust.HistoricalBaseUnknownForTest)
	check(covered, nexttrust.HistoricalBaseUnknownForTest)
	t.Log("older exact base witnesses now behind horizon, wrong artifact / invalid signature rejected; no import or merge")
}
