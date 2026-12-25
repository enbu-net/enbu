package nexttrust_test

import (
	"testing"

	"github.com/enbu-net/enbu/pkg/artifact/nextfixtureoci"
	"github.com/enbu-net/enbu/pkg/artifact/nextpinlocal"
	"github.com/enbu-net/enbu/pkg/artifact/nextrepo"
	"github.com/enbu-net/enbu/pkg/artifact/nexttrust"
)

func TestCandidatePinActualLocalOCIReceiptPersistence(t *testing.T) {
	t.Parallel()
	f := buildActualCutAuthor(t, true)
	plan, err := nextrepo.PrepareCandidateFirstCut(t.Context(), f.source, &f.input, f.device.signer, f.budget)
	if err != nil {
		t.Fatal(err)
	}
	bundles := append(append([]nexttrust.CandidateFixtureBundle{}, f.bundles...), plan.Bundles...)
	_, locs, err := nexttrust.BuildCandidateFixtureReader(bundles, nexttrust.CandidateFixtureReaderBudget{MaxRoots: 9, MaxObjects: 128, MaxBytes: 64 << 20})
	if err != nil {
		t.Fatal(err)
	}
	r := newPublishingRegistry()
	pub, host := useFixturePublisher(t, r)
	b := publicationBudget(9, nextfixtureoci.ReuseUploadedBlobInOperation)
	p, err := pub.Publish(t.Context(), bundles, locs, b)
	if err != nil || p == nil {
		t.Fatal(err)
	}
	reader, err := nextfixtureoci.NewLocalReader(host, testControlRepo, testDataRepo, p.Bindings, b.Roots)
	if err != nil {
		t.Fatal(err)
	}
	g, err := nexttrust.VerifyCandidateGenesisPin(t.Context(), reader, &f.input.Initial, &f.input.InitialCoverage, f.budget.Fixture)
	if err != nil {
		t.Fatal(err)
	}
	c, err := nexttrust.VerifyCandidateFirstCutPin(t.Context(), reader, &f.input, &plan.Cut, f.budget.Fixture)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	store, err := nextpinlocal.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = store.Close() }()
	if got, err := store.Commit(t.Context(), g, 0); err != nil || got == nil || got.LocalGeneration != 1 {
		t.Fatal(got, err)
	}
	if got, err := store.Commit(t.Context(), c, 1); err != nil || got == nil || got.LocalGeneration != 2 || got.Value.Anchor != plan.Cut.Anchor.Owner {
		t.Fatal(got, err)
	}
	fresh, err := nextpinlocal.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = fresh.Close() }()
	if got, err := fresh.Read(t.Context()); err != nil || got == nil || got.Value.Anchor != plan.Cut.Anchor.Owner || got.Value.Sequence != 1 || got.LocalGeneration != 2 {
		t.Fatal(got, err)
	}
}
