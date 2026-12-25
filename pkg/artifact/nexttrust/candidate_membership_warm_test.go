package nexttrust_test

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/enbu-net/enbu/pkg/artifact/nextfixtureoci"
	"github.com/enbu-net/enbu/pkg/artifact/nextissuancelocal"
	"github.com/enbu-net/enbu/pkg/artifact/nextpinlocal"
	"github.com/enbu-net/enbu/pkg/artifact/nextrepo"
	"github.com/enbu-net/enbu/pkg/artifact/nexttrust"
)

func TestCandidateMembershipWarmIssuanceAfterRestart(t *testing.T) {
	t.Parallel()
	f := buildActualPromotion(t, false)
	a := f.admission
	ctx := t.Context()
	init := &a.first.input.Initial
	coverage := &a.first.input.InitialCoverage
	b := a.first.budget.Fixture
	promotion, err := nextrepo.PrepareCandidateWriterPromotion(ctx, f.source, &f.request, a.first.device.signer, a.first.budget)
	if err != nil {
		t.Fatal(err)
	}
	plan := &nexttrust.CandidateCutPlan{Cut: promotion.Cut, Bundles: promotion.Bundles}
	change := nexttrust.CandidateMembershipChange{Mode: nexttrust.CandidateMembershipWriterPromotion, Participant: a.join.Device, ExpectedApproval: f.request.ExpectedApproval}
	admission := nexttrust.CandidateMembershipChange{Mode: nexttrust.CandidateMembershipReaderAdmission, Participant: a.join.Device, Join: &a.request.Approval, Commits: []nexttrust.CandidateFixtureLocator{a.first.creation.Locator}}
	_, locs, err := nexttrust.BuildCandidateFixtureReader(f.bundles, nexttrust.CandidateFixtureReaderBudget{MaxRoots: 10, MaxObjects: 128, MaxBytes: 32 << 20})
	if err != nil {
		t.Fatal(err)
	}
	fault := &issuanceFaultRegistry{r: newPublishingRegistry()}
	srv := httptest.NewServer(fault)
	t.Cleanup(srv.Close)
	host := strings.TrimPrefix(srv.URL, "http://")
	pub, err := nextfixtureoci.NewLocalFixturePublisher(host, testControlRepo, testDataRepo)
	if err != nil {
		t.Fatal(err)
	}
	pb := publicationBudget(13, nextfixtureoci.ReuseUploadedBlobInOperation)
	base, err := pub.Publish(ctx, f.bundles, locs, pb)
	if err != nil {
		t.Fatal(err)
	}
	// The warm operation intentionally omits the original creation,
	// join, original Snapshot and Coverage from its read boundary.
	minimal := boundedBindings(t, base.Bindings, init.Root, init.Grant, init.Anchor, f.prior.Cut.Anchor, f.prior.Cut.Snapshot, f.prior.Cut.Coverage)
	var bs []nexttrust.CandidateFixtureBundle
	for _, binding := range minimal {
		for j, l := range locs {
			if binding.Locator == l {
				bs = append(bs, f.bundles[j])
				break
			}
		}
	}
	source, _, err := nexttrust.BuildCandidateFixtureReader(bs, nexttrust.CandidateFixtureReaderBudget{MaxRoots: 6, MaxObjects: 128, MaxBytes: 32 << 20})
	if err != nil {
		t.Fatal(err)
	}
	reader, err := nextfixtureoci.NewLocalReader(host, testControlRepo, testDataRepo, base.Bindings, pb.Roots)
	if err != nil {
		t.Fatal(err)
	}
	genesis, err := nexttrust.VerifyCandidateGenesisPin(ctx, reader, init, coverage, b)
	if err != nil {
		t.Fatal(err)
	}
	prior, err := nexttrust.VerifyCandidateMembershipPin(ctx, reader, init, coverage, genesis, &admission, &f.prior.Cut, b)
	if err != nil {
		t.Fatal(err)
	}
	prepared, err := nexttrust.PrepareCandidateMembershipIssuance(ctx, source, init, coverage, prior, &change, plan, b, 16<<20)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	pin, err := nextpinlocal.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = pin.Commit(ctx, genesis, 0); err != nil {
		t.Fatal(err)
	}
	if _, err = pin.Commit(ctx, prior, 1); err != nil {
		t.Fatal(err)
	}
	svc, err := nextissuancelocal.NewMembership(pin, host, testControlRepo, testDataRepo, minimal, *pb)
	if err != nil {
		t.Fatal(err)
	}
	x := &membershipIssuanceFixture{plan: plan, fault: fault, pb: pb}
	x.setFault(t, 0, http.MethodPut, true)
	if got, err := svc.BeginMembership(ctx, prepared, init, coverage, prior, &change, b, 2); got != nil || err == nil {
		t.Fatal(got, err)
	}
	if hits, accepted := fault.disable(); hits == 0 || accepted == 0 {
		t.Fatal(hits, accepted)
	}
	if err = pin.Close(); err != nil {
		t.Fatal(err)
	}
	pin, err = nextpinlocal.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = pin.Close() }()
	svc, err = nextissuancelocal.NewMembership(pin, host, testControlRepo, testDataRepo, minimal, *pb)
	if err != nil {
		t.Fatal(err)
	}
	// Reconstruct the prior live receipt after restart using the
	// retained chain, not the persisted pin or prior in-memory pointer.
	reconstructed, err := nexttrust.VerifyCandidateMembershipPin(ctx, reader, init, coverage, genesis, &admission, &f.prior.Cut, b)
	if err != nil {
		t.Fatal(err)
	}
	out, err := svc.ResumeMembership(ctx, init, coverage, reconstructed, &change, b, 2)
	if err != nil || out.Pin.Value.Sequence != 2 || out.Pin.LocalGeneration != 3 || out.Pin.Value.Anchor != plan.Cut.Anchor.Owner {
		t.Fatal(out, err)
	}
	if _, err = out.Receipt.MembershipValue(); err != nil {
		t.Fatal(err)
	}
	if _, err = pin.ReadIssuance(ctx); !errors.Is(err, nextpinlocal.ErrNoCandidateIssuance) {
		t.Fatal(err)
	}
}
