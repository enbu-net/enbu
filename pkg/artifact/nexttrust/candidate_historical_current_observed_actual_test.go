package nexttrust_test

import (
	"errors"
	"slices"
	"testing"

	"github.com/enbu-net/enbu/pkg/artifact/nextpinlocal"
	"github.com/enbu-net/enbu/pkg/artifact/nexttrust"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
)

func TestHistoricalCurrentObservedProjectionActualWholeCommits(t *testing.T) {
	t.Parallel()
	st := newPublicPositionalSeries(t)
	x := st.x
	initial := &x.f.input.Initial
	b := x.f.budget.Fixture
	req := &nexttrust.CandidateCreationInput{Metadata: nextwire.Metadata{Name: "synthetic second artifact", MediaType: "text/plain", Merge: nextwire.MergeOpaque, Tags: []string{}, Annotations: map[string]string{}}, Data: []byte("synthetic observed dependency")}
	st.step(t, st.newJoin(t, 1))
	view := makeHistoricalLateFixtureView(t, st)
	second, e := nexttrust.PrepareHistoricalObservedSecondCreationForTest(t.Context(), view.source, view.witness, initial, st.prior, x.f.device.signer, req, nexttrust.CandidateCreationBudget(x.f.budget))
	if e != nil || second == nil {
		t.Fatal(e)
	}
	p, e := x.pub.Publish(t.Context(), []nexttrust.CandidateFixtureBundle{second.Bundle}, []nexttrust.CandidateFixtureLocator{second.Locator}, st.budget)
	if e != nil || p == nil {
		t.Fatal(e)
	}
	st.bindings = append(st.bindings, p.Bindings...)
	in := st.newJoin(t, 2)
	in.Commits = []nexttrust.CandidateFixtureLocator{second.Locator}
	seeded := st.step(t, in)
	sourceAnchor := seeded.Cut.Anchor.Owner
	view = makeHistoricalLateFixtureView(t, st)
	baseA, baseB := x.f.creation.Version, second.Version
	writes := x.r.publicationCounts()
	plans, e := nexttrust.PrepareHistoricalObservedFixturesForTest(t.Context(), view.source, view.witness, initial, st.prior, x.f.device.signer, baseA, baseB, req, nexttrust.CandidateCreationBudget(x.f.budget))
	if e != nil || len(plans) != 5 || writes != x.r.publicationCounts() {
		t.Fatal("actual observed fixtures", e)
	}
	var bundles []nexttrust.CandidateFixtureBundle
	var locs []nexttrust.CandidateFixtureLocator
	for i := range plans {
		bundles = append(bundles, plans[i].Bundle)
		locs = append(locs, plans[i].Locator)
	}
	p, e = x.pub.Publish(t.Context(), bundles, locs, st.budget)
	if e != nil || p == nil {
		t.Fatal(e)
	}
	st.bindings = append(st.bindings, p.Bindings...)
	view = makeHistoricalLateFixtureView(t, st)
	observe := func(selected []nexttrust.CandidateFixtureLocator, budget nexttrust.CandidateFixtureBudget) (*nexttrust.HistoricalCurrentObservedForTest, error) {
		t.Helper()
		old, e := st.store.Read(t.Context())
		if e != nil {
			t.Fatal(e)
		}
		writes := x.r.publicationCounts()
		out, err := nexttrust.ObserveHistoricalCurrentObservedForTest(t.Context(), view.source, view.witness, initial, st.prior, sourceAnchor, plans[3].Locator, selected, budget)
		after, e := st.store.Read(t.Context())
		if e != nil || after == nil || *after != *old || x.r.publicationCounts() != writes {
			t.Fatal("observed projection wrote", e)
		}
		if _, e = st.store.ReadIssuance(t.Context()); !errors.Is(e, nextpinlocal.ErrNoCandidateIssuance) {
			t.Fatal(e)
		}
		return out, err
	}
	check := func(selected []nexttrust.CandidateFixtureLocator, aKnown, aUnknown, bKnown, bUnknown []nextwire.VersionID, wantStates map[nextwire.StatementID]nexttrust.ReplayObservation) {
		t.Helper()
		m0, b0, _ := x.r.counts()
		out, e := observe(selected, b)
		pin, pinErr := st.prior.Value()
		if pinErr != nil {
			t.Fatal(pinErr)
		}
		if e != nil || out == nil || out.Source != plans[3].Locator.Owner.Statement || out.Current != pin.Anchor || len(out.Edits) != 2 || len(out.Selected) != len(wantStates) {
			t.Fatal("projection", out, e)
		}
		if out.Edits[0].Artifact != baseA.Artifact || out.Edits[1].Artifact != baseB.Artifact {
			t.Fatal("signed edit order", out.Edits)
		}
		for _, row := range out.Edits {
			k, u := aKnown, aUnknown
			switch row.Artifact {
			case baseA.Artifact:
			case baseB.Artifact:
				k, u = bKnown, bUnknown
			default:
				t.Fatal("unrelated observed row")
			}
			if !slices.Equal(row.Established, k) || !slices.Equal(row.Unestablished, u) {
				t.Fatal("exact ordered subset", row, k, u)
			}
		}
		seen := make(map[nextwire.StatementID]bool, len(out.Selected))
		for _, state := range out.Selected {
			if want, ok := wantStates[state.Statement]; !ok || state.State != want || seen[state.Statement] {
				t.Fatal("replay result", state, want)
			}
			seen[state.Statement] = true
		}
		m1, b1, _ := x.r.counts()
		t.Logf("selected %d current direct roots -> signed observed partition %d+%d established, %d+%d unestablished; GET%d/%d", len(selected), len(aKnown), len(bKnown), len(aUnknown), len(bUnknown), m1-m0, b1-b0)
	}
	one, two, pending := plans[0], plans[1], plans[2]
	pendingA, pendingB := pending.Versions[0], pending.Versions[1]
	aKnown := []nextwire.VersionID{baseA, one.Versions[0]}
	bKnown := []nextwire.VersionID{baseB}
	all := []nexttrust.CandidateFixtureLocator{two.Locator, pending.Locator, one.Locator}
	states := map[nextwire.StatementID]nexttrust.ReplayObservation{one.Locator.Owner.Statement: nexttrust.ReplayAppliedSupplied, two.Locator.Owner.Statement: nexttrust.ReplayAppliedSupplied, pending.Locator.Owner.Statement: nexttrust.ReplayPendingDependencies}
	// W1 output is established even after W2 replaced it; neither
	// output of the pending whole multi-edit Commit is established.
	check(all, aKnown, []nextwire.VersionID{pendingA}, bKnown, []nextwire.VersionID{pendingB}, states)
	check([]nexttrust.CandidateFixtureLocator{one.Locator, two.Locator, pending.Locator}, aKnown, []nextwire.VersionID{pendingA}, bKnown, []nextwire.VersionID{pendingB}, states)
	// Omitted W1 means W2 is now pending. No global unknown claim.
	check([]nexttrust.CandidateFixtureLocator{two.Locator, pending.Locator}, []nextwire.VersionID{baseA}, []nextwire.VersionID{one.Versions[0], pendingA}, bKnown, []nextwire.VersionID{pendingB}, map[nextwire.StatementID]nexttrust.ReplayObservation{two.Locator.Owner.Statement: nexttrust.ReplayPendingDependencies, pending.Locator.Owner.Statement: nexttrust.ReplayPendingDependencies})
	cmp := routeComparison{s: st}
	path := historicalFixtureManifestPath(t, st.bindings, one.Locator)
	expectError := func(selected []nexttrust.CandidateFixtureLocator, budget nexttrust.CandidateFixtureBudget) {
		t.Helper()
		out, e := observe(selected, budget)
		if e == nil || out != nil {
			t.Fatal("partial projection on failure", out, e)
		}
	}
	cmp.withDamagedRetainedObject(t, path, false, func() { expectError(all, b) })
	cmp.withDamagedRetainedObject(t, path, true, func() { expectError(all, b) })
	small := b
	small.Replay.MaxCommits = 2
	expectError(all, small)
	small = b
	small.Replay.MaxDependencies = 0
	expectError(all, small)
	// The existing isolated admission author only supports one
	// direct Commit. Cut a competing W3 from A0, neither W1/W2
	// nor the pending/late source. No broad authoring change here.
	in2 := st.newJoin(t, 3)
	in2.Commits = []nexttrust.CandidateFixtureLocator{plans[4].Locator}
	cut := st.step(t, in2)
	view = makeHistoricalLateFixtureView(t, st)
	status, e := nexttrust.ReadCandidateScaleAuthorityStatus(t.Context(), view.source, initial, st.prior, b)
	if e != nil || status == nil || len(status.Live) != 2 || !slices.Contains(status.Live, plans[4].Versions[0]) || !slices.Contains(status.Live, baseB) {
		t.Fatal("actual live cut", status, e)
	}
	if status.Pin.Anchor != cut.Cut.Anchor.Owner {
		t.Fatal("wrong current pin")
	}
	oldState, e := nexttrust.ObserveHistoricalLateSourceForTest(t.Context(), view.source, view.witness, initial, st.prior, sourceAnchor, plans[3].Locator, []nexttrust.CandidateFixtureLocator{cut.Cut.Coverage}, b)
	if e != nil || oldState == nil || !oldState.SourceAuthenticated || oldState.Coverage != nexttrust.HistoricalLateUnlistedKnownWindowForTest {
		t.Fatal("actual old source coverage", oldState, e)
	}
	check(nil, nil, []nextwire.VersionID{baseA, one.Versions[0], pendingA}, bKnown, []nextwire.VersionID{pendingB}, nil)
	expectError([]nexttrust.CandidateFixtureLocator{one.Locator}, b)
	t.Log("current cut replaced old A versions; retained source's signed ordered observed projection keeps only known B, not new winner; no import or partial source application")
}
