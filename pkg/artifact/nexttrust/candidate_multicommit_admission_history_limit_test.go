package nexttrust_test

import (
	"bytes"
	"fmt"
	"slices"
	"testing"

	"github.com/enbu-net/enbu/pkg/artifact/nextfixtureoci"
	"github.com/enbu-net/enbu/pkg/artifact/nextrepo"
	"github.com/enbu-net/enbu/pkg/artifact/nexttrust"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
)

// A protocol display-summary limit is not a data-acceptance limit.
// This fixture explicitly budgets 65 actual signed direct Commit roots,
// without changing any ordinary/default replay or publication budget.
func TestCandidateScaleMultiCommitHistoryLimitActualDataNotDropped(t *testing.T) {
	t.Parallel()
	st := newPublicPositionalSeries(t)
	x := st.x
	ctx := t.Context()
	initial := &x.f.input.Initial
	st.budget = publicationBudget(96, nextfixtureoci.ReuseUploadedBlobInOperation)
	x.f.budget.Fixture.Replay.MaxCommits = 80
	x.f.budget.Fixture.Replay.MaxVersions = 128
	x.f.budget.Fixture.Replay.MaxDependencies = 256
	x.f.budget.Fixture.Payload.MaxItems = 8192
	b := x.f.budget.Fixture
	bundles := make([]nexttrust.CandidateFixtureBundle, 0, 64)
	locs := make([]nexttrust.CandidateFixtureLocator, 0, 64)
	versions := []nextwire.VersionID{x.f.creation.Version}
	for i := range 64 {
		req := &nexttrust.CandidateCreationInput{Metadata: nextwire.Metadata{Name: fmt.Sprintf("synthetic history %d", i), MediaType: "text/plain", Merge: nextwire.MergeOpaque, Tags: []string{}, Annotations: map[string]string{}}, Data: []byte{byte(i)}}
		p, e := nextrepo.PrepareCandidateCreation(ctx, x.f.source, initial, x.f.device.signer, req, nexttrust.CandidateCreationBudget(x.f.budget))
		if e != nil || p == nil {
			t.Fatal(i, e)
		}
		bundles = append(bundles, p.Bundle)
		locs = append(locs, p.Locator)
		versions = append(versions, p.Version)
	}
	pub, e := x.pub.Publish(ctx, bundles, locs, st.budget)
	if e != nil || pub == nil {
		t.Fatal(e)
	}
	st.bindings = append(st.bindings, pub.Bindings...)
	input := st.newJoin(t, 1)
	input.Commits = append(input.Commits, locs...)
	slices.Reverse(input.Commits)
	plan := st.step(t, input)
	view := makeHistoricalLateFixtureView(t, st)
	status, e := nexttrust.ReadCandidateScaleAuthorityStatus(ctx, view.source, initial, st.prior, b)
	if e != nil || status == nil || len(status.Live) != 65 || status.Pin.Anchor != plan.Cut.Anchor.Owner || status.HistoryPages != 1 {
		t.Fatal("summary limit lost accepted data", status, e)
	}
	for _, v := range versions {
		if !slices.Contains(status.Live, v) {
			t.Fatal("lost accepted version", v)
		}
	}
	h, e := nexttrust.InspectMultiScaleCutHistoryForTest(ctx, view.source, view.witness, initial, st.prior, b)
	if e != nil || h == nil || h.Pages != 1 || h.Omitted != 1 || len(h.Covered) != 65 || len(h.Groups) != 64 {
		t.Fatal("actual history prefix", h, e)
	}
	want := make([]nextwire.StatementID, 0, len(input.Commits))
	for _, loc := range input.Commits {
		want = append(want, loc.Owner.Statement)
	}
	slices.SortFunc(want, func(a, b nextwire.StatementID) int { return bytes.Compare(a[:], b[:]) })
	if !slices.Equal(h.Covered, want) {
		t.Fatal("coverage omitted a data Commit")
	}
	for i, g := range h.Groups {
		if g.Commit != want[i+1] || g.EditCount != 1 || len(g.Edits) != 1 || g.Edits[0].Operation != "set" {
			t.Fatal("noncanonical prefix omission", i, g)
		}
	}
	t.Logf("actual local cut: all %d signed data Commits/live versions, one page %d groups, %d omitted prefix, no acceptance cap changed", len(h.Covered), len(h.Groups), h.Omitted)
}
