package nexttrust_test

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"testing"

	"github.com/enbu-net/enbu/pkg/artifact/nextfixtureoci"
	"github.com/enbu-net/enbu/pkg/artifact/nextrepo"
	"github.com/enbu-net/enbu/pkg/artifact/nexttrust"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
)

type actualSecondCutFixture struct {
	first                        actualCutAuthorFixture
	previous                     *nexttrust.CandidateFirstCutPlan
	update                       *nexttrust.CandidateCreationPlan
	input                        nexttrust.CandidateSecondCutInput
	budget                       nexttrust.CandidateFirstCutBudget
	firstBundles, updatedBundles []nexttrust.CandidateFixtureBundle
	updatedSource                *nexttrust.CandidateFixtureReader
	data                         []byte
}

func buildActualSecondCut(t *testing.T) *actualSecondCutFixture {
	t.Helper()
	return buildActualSecondCutMode(t, false)
}
func buildActualSecondCutMode(t *testing.T, positional bool) *actualSecondCutFixture {
	t.Helper()
	first := buildActualCutAuthorMode(t, true, positional)
	ctx := t.Context()
	previous, err := nextrepo.PrepareCandidateFirstCut(ctx, first.source, &first.input, first.device.signer, first.budget)
	if err != nil {
		t.Fatal(err)
	}
	firstBundles := append(append([]nexttrust.CandidateFixtureBundle{}, first.bundles...), previous.Bundles...)
	source, _, err := nexttrust.BuildCandidateFixtureReader(firstBundles, nexttrust.CandidateFixtureReaderBudget{MaxRoots: 9, MaxObjects: 128, MaxBytes: 64 << 20})
	if err != nil {
		t.Fatal(err)
	}
	b := first.budget
	b.Fixture.Material.MaxRequests = 2
	b.Fixture.Material.MaxChunks = 4
	b.Fixture.Material.MaxFetchedBytes = 32 << 20
	second := nexttrust.CandidateSecondCutContext{First: first.input, Previous: previous.Cut}
	data := bytes.Repeat([]byte{3, 1, 4, 1, 5}, int(nextwire.MaterialChunkBytes)/5+4)
	req := &nexttrust.CandidateUpdateInput{Expected: first.creation.Version, Value: nexttrust.CandidateCreationInput{Metadata: nextwire.Metadata{Name: "actual updated file", MediaType: "application/octet-stream", Merge: nextwire.MergeOpaque, Tags: []string{}, Annotations: map[string]string{}}, Data: data, Blob: true}}
	wrong := *req
	wrong.Expected.Commit[0] ^= 1
	cb := nexttrust.CandidateCreationBudget(b)
	if got, err := nextrepo.PrepareCandidateSecondUpdate(ctx, source, &second, first.device.signer, &wrong, cb); got != nil || !errors.Is(err, nexttrust.ErrReference) {
		t.Fatal(got, err)
	}
	update, err := nextrepo.PrepareCandidateSecondUpdate(ctx, source, &second, first.device.signer, req, cb)
	if err != nil || update.Version.Artifact != first.creation.Version.Artifact || update.Version.Commit == first.creation.Version.Commit {
		t.Fatal(update, err)
	}
	updatedBundles := append(append([]nexttrust.CandidateFixtureBundle{}, firstBundles...), update.Bundle)
	updatedSource, _, err := nexttrust.BuildCandidateFixtureReader(updatedBundles, nexttrust.CandidateFixtureReaderBudget{MaxRoots: 10, MaxObjects: 128, MaxBytes: 64 << 20})
	if err != nil {
		t.Fatal(err)
	}
	return &actualSecondCutFixture{first: first, previous: previous, update: update, input: nexttrust.CandidateSecondCutInput{Context: second, Update: update.Locator}, budget: b, firstBundles: firstBundles, updatedBundles: updatedBundles, updatedSource: updatedSource, data: data}
}
func TestCandidateActualSecondCutLocalOCIHistoryAndVersions(t *testing.T) {
	t.Parallel()
	checkActualSecondCutMode(t, false)
}
func TestCandidatePositionalActualSecondCutLocalOCIHistoryAndVersions(t *testing.T) {
	t.Parallel()
	checkActualSecondCutMode(t, true)
}
func checkActualSecondCutMode(t *testing.T, positional bool) {
	t.Helper()
	f := buildActualSecondCutMode(t, positional)
	ctx := t.Context()
	plan, err := nextrepo.PrepareCandidateSecondCut(ctx, f.updatedSource, &f.input, f.first.device.signer, f.budget)
	if err != nil {
		t.Fatal(err)
	}
	prior := f.previous.Bundles[1].Objects
	curr := plan.Bundles[1].Objects
	if len(prior) != 5 || len(curr) != 6 || !bytes.Equal(prior[2], curr[2]) {
		t.Fatal("previous page was not independently carried")
	}
	for i, chunk := range f.update.Bundle.Objects[2:] {
		if !bytes.Equal(chunk, curr[4+i]) {
			t.Fatal("changed material was not carried exactly")
		}
		for _, old := range prior[3:] {
			if bytes.Equal(chunk, old) {
				t.Fatal("new update reused old ciphertext")
			}
		}
	}
	bundles := append(append([]nexttrust.CandidateFixtureBundle{}, f.updatedBundles...), plan.Bundles...)
	source, locs, err := nexttrust.BuildCandidateFixtureReader(bundles, nexttrust.CandidateFixtureReaderBudget{MaxRoots: 13, MaxObjects: 128, MaxBytes: 64 << 20})
	if err != nil {
		t.Fatal(err)
	}
	obs, err := nexttrust.CheckCandidateSecondCut(ctx, source, &f.input, &plan.Cut, f.budget.Fixture)
	checkSecondCutObservation(t, f, plan, obs, err)
	// Separate actual publication operations: genesis/first creation,
	// first Cut, update Commit, then second Cut, each ordered data first.
	reg := newPublishingRegistry()
	pub, host := useFixturePublisher(t, reg)
	pb := publicationBudget(13, nextfixtureoci.ReuseUploadedBlobInOperation)
	bindings := make([]nexttrust.CandidateOCIRootBinding, 0, 13)
	orders := [][]int{{0, 1, 2, 3, 4, 5}, {7, 8, 6}, {9}, {11, 12, 10}}
	for i, order := range orders {
		group := make([]nexttrust.CandidateFixtureBundle, 0, len(order))
		ll := make([]nexttrust.CandidateFixtureLocator, 0, len(order))
		for _, at := range order {
			group = append(group, bundles[at])
			ll = append(ll, locs[at])
		}
		got, err := pub.Publish(ctx, group, ll, pb)
		if err != nil {
			t.Fatal(i, err)
		}
		bindings = append(bindings, got.Bindings...)
		if i == 1 {
			reader, err := nextfixtureoci.NewLocalReader(host, testControlRepo, testDataRepo, bindings, pb.Roots)
			if err != nil {
				t.Fatal(err)
			}
			first, err := nexttrust.CheckCandidateFirstCut(ctx, reader, &f.first.input, &f.previous.Cut, f.budget.Fixture)
			if err != nil || first.Material.Digest != nextwire.Digest(sha256.Sum256(f.first.data)) {
				t.Fatal(first, err)
			}
		}
	}
	reader, err := nextfixtureoci.NewLocalReader(host, testControlRepo, testDataRepo, bindings, pb.Roots)
	if err != nil {
		t.Fatal(err)
	}
	obs, err = nexttrust.CheckCandidateSecondCut(ctx, reader, &f.input, &plan.Cut, f.budget.Fixture)
	checkSecondCutObservation(t, f, plan, obs, err)
	checkSecondCutCoverage(t, f, plan, reader)
	m, n, other := reg.counts()
	if other != 0 {
		t.Fatal(other)
	}
	pc := reg.publicationCounts()
	t.Logf("two actual material versions %d/%d bytes, 2 history pages, 2 distinct coverage deltas; HEAD=%d POST=%d blobPUT=%d manifestPUT=%d GET manifest=%d blob=%d", len(f.first.data), len(f.data), pc.heads, pc.posts, pc.blobPuts, pc.manifestPuts, m, n)
}
func checkSecondCutObservation(t *testing.T, f *actualSecondCutFixture, plan *nexttrust.CandidateSecondCutPlan, obs *nexttrust.CandidateSecondCutObservation, err error) {
	t.Helper()
	if err != nil || obs == nil || obs.Anchor != plan.Cut.Anchor.Owner || obs.HistoryPages != 2 ||
		obs.Covered != f.update.Commit.Statement || obs.Old.Version != f.first.creation.Version || obs.Updated.Version != f.update.Version ||
		obs.Old.Digest != nextwire.Digest(sha256.Sum256(f.first.data)) || obs.Updated.Digest != nextwire.Digest(sha256.Sum256(f.data)) ||
		obs.Old.VerifiedBytes != uint64(len(f.first.data)) || obs.Updated.VerifiedBytes != uint64(len(f.data)) {
		t.Fatal(obs, err)
	}
}
func checkSecondCutCoverage(t *testing.T, f *actualSecondCutFixture, plan *nexttrust.CandidateSecondCutPlan, source *nexttrust.CandidateFixtureOCIReader) {
	t.Helper()
	initial := f.first.input.Initial.Anchor.Owner
	prev := f.previous.Cut.Anchor.Owner
	in := &nexttrust.CandidateFixtureSequenceInput{Initial: f.first.input.Initial, InitialCoverage: f.first.input.InitialCoverage, Epochs: []nexttrust.CandidateFixtureEpoch{
		{Commits: []nexttrust.CandidateFixtureLocator{f.first.creation.Locator}, Cut: f.previous.Cut},
		{Commits: []nexttrust.CandidateFixtureLocator{f.update.Locator}, Cut: plan.Cut, Queries: []nexttrust.CandidateFixtureLateQuery{
			{MadeUnder: initial, Statement: f.first.creation.Commit.Statement}, {MadeUnder: prev, Statement: f.update.Commit.Statement},
			{MadeUnder: prev, Statement: f.first.creation.Commit.Statement},
		}},
	}}
	b := &nexttrust.CandidateFixtureSequenceBudget{Fixture: f.budget.Fixture, MaxCuts: 2, MaxRetainedAnchors: 3, MaxRetainedReceipts: 2, MaxQueries: 3}
	got, err := nexttrust.RunCandidateFixtureSequence(t.Context(), source, in, b)
	if err != nil || len(got.Cuts) != 2 || got.PeakRetainedAnchors != 3 || got.PeakRetainedReceipts != 2 {
		t.Fatal(got, err)
	}
	last := got.Cuts[1]
	if last.Applied != 1 || last.Late[0].State != nexttrust.CandidateLateListed || last.Late[1].State != nexttrust.CandidateLateListed || last.Late[2].State != nexttrust.CandidateLateNotListed {
		t.Fatal(last)
	}
}
func TestCandidateSecondCutRejectsMissingCarriedPageAndStaleUpdate(t *testing.T) {
	t.Parallel()
	f := buildActualSecondCut(t)
	ctx := t.Context()
	bad := f.input
	bad.Update = f.first.creation.Locator
	if got, err := nextrepo.PrepareCandidateSecondCut(ctx, f.updatedSource, &bad, f.first.device.signer, f.budget); got != nil || !errors.Is(err, nexttrust.ErrReference) {
		t.Fatal(got, err)
	}
	plan, err := nextrepo.PrepareCandidateSecondCut(ctx, f.updatedSource, &f.input, f.first.device.signer, f.budget)
	if err != nil {
		t.Fatal(err)
	}
	plan.Bundles[1].Objects = append(plan.Bundles[1].Objects[:2], plan.Bundles[1].Objects[3:]...)
	combined := append(append([]nexttrust.CandidateFixtureBundle{}, f.updatedBundles...), plan.Bundles...)
	source, locs, err := nexttrust.BuildCandidateFixtureReader(combined, nexttrust.CandidateFixtureReaderBudget{MaxRoots: 13, MaxObjects: 128, MaxBytes: 64 << 20})
	if err != nil {
		t.Fatal(err)
	}
	plan.Cut.Snapshot = locs[11]
	if got, err := nexttrust.CheckCandidateSecondCut(ctx, source, &f.input, &plan.Cut, f.budget.Fixture); got != nil || !errors.Is(err, nexttrust.ErrFixtureObjectMissing) {
		t.Fatal(got, err)
	}
	b := f.budget.Fixture
	b.Material.MaxRequests = 1
	if got, err := nexttrust.CheckCandidateSecondCut(ctx, source, &f.input, &plan.Cut, b); got != nil || !errors.Is(err, nextwire.ErrPayloadBudget) {
		t.Fatal(got, err)
	}
}

func TestCandidateSecondCutCorrectlySignedIncorrectHistoryRejects(t *testing.T) {
	t.Parallel()
	f := buildActualSecondCut(t)
	ctx := t.Context()
	plan, err := nextrepo.PrepareCandidateSecondCut(ctx, f.updatedSource, &f.input, f.first.device.signer, f.budget)
	if err != nil {
		t.Fatal(err)
	}
	combined := append(append([]nexttrust.CandidateFixtureBundle{}, f.updatedBundles...), plan.Bundles...)
	source, _, err := nexttrust.BuildCandidateFixtureReader(combined, nexttrust.CandidateFixtureReaderBudget{MaxRoots: 13, MaxObjects: 128, MaxBytes: 64 << 20})
	if err != nil {
		t.Fatal(err)
	}
	bad, err := nexttrust.CandidateIncorrectSecondHistoryForTest(ctx, source, &f.input, plan, f.first.device.signer, f.budget.Fixture)
	if err != nil || bad.Cut.Anchor.Owner == plan.Cut.Anchor.Owner {
		t.Fatal(err)
	}
	combined = append(append([]nexttrust.CandidateFixtureBundle{}, f.updatedBundles...), bad.Bundles...)
	source, _, err = nexttrust.BuildCandidateFixtureReader(combined, nexttrust.CandidateFixtureReaderBudget{MaxRoots: 13, MaxObjects: 128, MaxBytes: 64 << 20})
	if err != nil {
		t.Fatal(err)
	}
	if got, err := nexttrust.CheckCandidateSecondCut(ctx, source, &f.input, &bad.Cut, f.budget.Fixture); got != nil || !errors.Is(err, nexttrust.ErrCandidateHistoryMismatch) {
		t.Fatal(got, err)
	}
	// The independent data/Coverage proof remains valid: display
	// history corruption is not a retroactive edit rejection.
	seq := &nexttrust.CandidateFixtureSequenceInput{Initial: f.first.input.Initial, InitialCoverage: f.first.input.InitialCoverage, Epochs: []nexttrust.CandidateFixtureEpoch{{Commits: []nexttrust.CandidateFixtureLocator{f.first.creation.Locator}, Cut: f.previous.Cut}, {Commits: []nexttrust.CandidateFixtureLocator{f.update.Locator}, Cut: bad.Cut}}}
	b := &nexttrust.CandidateFixtureSequenceBudget{Fixture: f.budget.Fixture, MaxCuts: 2, MaxRetainedAnchors: 3, MaxRetainedReceipts: 2}
	if got, err := nexttrust.RunCandidateFixtureSequence(ctx, source, seq, b); err != nil || len(got.Cuts) != 2 || got.Cuts[1].Applied != 1 {
		t.Fatal(got, err)
	}
}

func TestCandidateSecondCutBothIndependentMaterialRootsRequired(t *testing.T) {
	t.Parallel()
	f := buildActualSecondCut(t)
	ctx := t.Context()
	plan, err := nextrepo.PrepareCandidateSecondCut(ctx, f.updatedSource, &f.input, f.first.device.signer, f.budget)
	if err != nil {
		t.Fatal(err)
	}
	combined := append(append([]nexttrust.CandidateFixtureBundle{}, f.updatedBundles...), plan.Bundles...)
	source, _, err := nexttrust.BuildCandidateFixtureReader(combined, nexttrust.CandidateFixtureReaderBudget{MaxRoots: 13, MaxObjects: 128, MaxBytes: 64 << 20})
	if err != nil {
		t.Fatal(err)
	}
	b := f.budget.Fixture
	b.Material.MaxChunks = 3 // two actual old and two actual new chunks
	if got, err := nexttrust.CheckCandidateSecondCut(ctx, source, &f.input, &plan.Cut, b); got != nil || !errors.Is(err, nextwire.ErrPayloadBudget) {
		t.Fatal(got, err)
	}
	for _, at := range []int{7, 11} {
		damaged := append([]nexttrust.CandidateFixtureBundle{}, combined...)
		damaged[at].Objects = damaged[at].Objects[:len(damaged[at].Objects)-1]
		reader, locs, err := nexttrust.BuildCandidateFixtureReader(damaged, nexttrust.CandidateFixtureReaderBudget{MaxRoots: 13, MaxObjects: 128, MaxBytes: 64 << 20})
		if err != nil {
			t.Fatal(err)
		}
		in, cut := f.input, plan.Cut
		if at == 7 {
			in.Context.Previous.Snapshot = locs[at]
		} else {
			cut.Snapshot = locs[at]
		}
		if got, err := nexttrust.CheckCandidateSecondCut(ctx, reader, &in, &cut, f.budget.Fixture); got != nil || !errors.Is(err, nexttrust.ErrFixtureObjectMissing) {
			t.Fatal(at, got, err)
		}
	}
}
