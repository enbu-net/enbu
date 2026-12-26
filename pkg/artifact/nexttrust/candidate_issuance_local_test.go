package nexttrust_test

import (
	"bytes"
	"errors"
	"testing"

	"github.com/enbu-net/enbu/pkg/artifact/nextfixtureoci"
	"github.com/enbu-net/enbu/pkg/artifact/nextpinlocal"
	"github.com/enbu-net/enbu/pkg/artifact/nextrepo"
	"github.com/enbu-net/enbu/pkg/artifact/nexttrust"
)

// Real local HTTP registry only. An isolated interruption after partial
// immutable root publication leaves pending exact bytes; a fresh reader
// cannot accept until all exact signed references exist.
func TestCandidateIssuanceActualLocalPublicationRetry(t *testing.T) {
	t.Parallel()
	f := buildActualCutAuthor(t, false)
	ctx := t.Context()
	plan, err := nextrepo.PrepareCandidateFirstCut(ctx, f.source, &f.input, f.device.signer, f.budget)
	if err != nil {
		t.Fatal(err)
	}
	_, baseLocs, err := nexttrust.BuildCandidateFixtureReader(f.bundles, nexttrust.CandidateFixtureReaderBudget{MaxRoots: 6, MaxObjects: 64, MaxBytes: 16 << 20})
	if err != nil {
		t.Fatal(err)
	}
	r := newPublishingRegistry()
	pub, host := useFixturePublisher(t, r)
	b := publicationBudget(9, nextfixtureoci.ReuseUploadedBlobInOperation)
	base, err := pub.Publish(ctx, f.bundles, baseLocs, b)
	if err != nil {
		t.Fatal(err)
	}
	reader, err := nextfixtureoci.NewLocalReader(host, testControlRepo, testDataRepo, base.Bindings, b.Roots)
	if err != nil {
		t.Fatal(err)
	}
	g, err := nexttrust.VerifyCandidateGenesisPin(ctx, reader, &f.input.Initial, &f.input.InitialCoverage, f.budget.Fixture)
	if err != nil {
		t.Fatal(err)
	}
	prepared, err := nexttrust.PrepareCandidateIssuance(ctx, f.source, &f.input, plan, g, f.budget.Fixture, 16<<20)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	s, err := nextpinlocal.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Commit(ctx, g, 0); err != nil {
		t.Fatal(err)
	}
	pending, err := s.StageIssuance(ctx, prepared, 1)
	if err != nil {
		t.Fatal(err)
	}
	wire := pending.Wire()
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	// Publish data first, no signed successor publication yet.
	partial, err := pub.Publish(ctx, []nexttrust.CandidateFixtureBundle{plan.Bundles[1]}, []nexttrust.CandidateFixtureLocator{plan.Cut.Snapshot}, b)
	if err != nil {
		t.Fatal(err)
	}
	bind := append(append([]nexttrust.CandidateOCIRootBinding{}, base.Bindings...), partial.Bindings...)
	reader, err = nextfixtureoci.NewLocalReader(host, testControlRepo, testDataRepo, bind, b.Roots)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := nexttrust.VerifyCandidateFirstCutPin(ctx, reader, &f.input, &plan.Cut, f.budget.Fixture); got != nil || err == nil {
		t.Fatal(got, err)
	}

	s, err = nextpinlocal.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	recovered, err := s.ReadIssuance(ctx)
	if err != nil || !bytes.Equal(recovered.Wire(), wire) {
		t.Fatal(err)
	}
	verified, err := nexttrust.VerifyRecoveredCandidateIssuance(ctx, f.source, &f.input, recovered, g, f.budget.Fixture)
	if err != nil {
		t.Fatal(err)
	}
	retry, err := verified.Plan()
	if err != nil || retry.Cut != plan.Cut {
		t.Fatal(err)
	}
	// Same immutable data object is published idempotently, then its
	// coverage, and only then the signed permanent Anchor.
	ordered := []nexttrust.CandidateFixtureBundle{retry.Bundles[1], retry.Bundles[2], retry.Bundles[0]}
	locs := []nexttrust.CandidateFixtureLocator{retry.Cut.Snapshot, retry.Cut.Coverage, retry.Cut.Anchor}
	final, err := pub.Publish(ctx, ordered, locs, b)
	if err != nil {
		t.Fatal(err)
	}
	bind = append(append([]nexttrust.CandidateOCIRootBinding{}, base.Bindings...), final.Bindings...)
	reader, err = nextfixtureoci.NewLocalReader(host, testControlRepo, testDataRepo, bind, b.Roots)
	if err != nil {
		t.Fatal(err)
	}
	receipt, err := nexttrust.VerifyCandidateFirstCutPin(ctx, reader, &f.input, &retry.Cut, f.budget.Fixture)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := s.CompleteIssuance(ctx, receipt, 1); err != nil || got.Value.Anchor != plan.Cut.Anchor.Owner || got.LocalGeneration != 2 {
		t.Fatal(got, err)
	}
	if _, err := s.ReadIssuance(ctx); !errors.Is(err, nextpinlocal.ErrNoCandidateIssuance) {
		t.Fatal(err)
	}
	c := r.publicationCounts()
	m, n, other := r.counts()
	if other != 0 {
		t.Fatal(other)
	}
	t.Logf("partial publication and retry exact: HEAD=%d POST=%d blobPUT=%d manifestPUT=%d; GET manifest=%d blob=%d", c.heads, c.posts, c.blobPuts, c.manifestPuts, m, n)
}
