package nexttrust_test

import (
	"bytes"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/nextfixtureoci"
	"github.com/enbu-net/enbu/pkg/artifact/nextissuancelocal"
	"github.com/enbu-net/enbu/pkg/artifact/nextpinlocal"
	"github.com/enbu-net/enbu/pkg/artifact/nextrepo"
	"github.com/enbu-net/enbu/pkg/artifact/nexttrust"
)

type membershipIssuanceFixture struct {
	a         *authoredAdmissionFixture
	plan      *nexttrust.CandidateCutPlan
	change    nexttrust.CandidateMembershipChange
	fault     *issuanceFaultRegistry
	host, dir string
	bindings  []nexttrust.CandidateOCIRootBinding
	pb        *nextfixtureoci.LocalFixturePublicationBudget
	prepared  *nexttrust.VerifiedCandidateIssuance
}

func newMembershipIssuanceFixture(t *testing.T) *membershipIssuanceFixture {
	t.Helper()
	a := buildAuthoredAdmission(t, false)
	ctx := t.Context()
	cut, err := nextrepo.PrepareCandidateReaderAdmission(ctx, a.source, &a.request, a.first.device.signer, a.first.budget)
	if err != nil {
		t.Fatal(err)
	}
	plan := &nexttrust.CandidateCutPlan{Cut: cut.Cut, Bundles: cut.Bundles}
	change := nexttrust.CandidateMembershipChange{Mode: nexttrust.CandidateMembershipReaderAdmission, Participant: a.join.Device, Join: &a.request.Approval, Commits: []nexttrust.CandidateFixtureLocator{a.first.creation.Locator}}
	_, locs, err := nexttrust.BuildCandidateFixtureReader(a.bundles, nexttrust.CandidateFixtureReaderBudget{MaxRoots: 7, MaxObjects: 128, MaxBytes: 32 << 20})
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
	pb := publicationBudget(10, nextfixtureoci.ReuseUploadedBlobInOperation)
	base, err := pub.Publish(ctx, a.bundles, locs, pb)
	if err != nil {
		t.Fatal(err)
	}
	reader, err := nextfixtureoci.NewLocalReader(host, testControlRepo, testDataRepo, base.Bindings, pb.Roots)
	if err != nil {
		t.Fatal(err)
	}
	init := &a.first.input.Initial
	coverage := &a.first.input.InitialCoverage
	prior, err := nexttrust.VerifyCandidateGenesisPin(ctx, reader, init, coverage, a.first.budget.Fixture)
	if err != nil {
		t.Fatal(err)
	}
	prepared, err := nexttrust.PrepareCandidateMembershipIssuance(ctx, a.source, init, coverage, prior, &change, plan, a.first.budget.Fixture, 16<<20)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	store, err := nextpinlocal.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = store.Commit(ctx, prior, 0); err != nil {
		t.Fatal(err)
	}
	if err = store.Close(); err != nil {
		t.Fatal(err)
	}
	return &membershipIssuanceFixture{a: a, plan: plan, change: change, fault: fault, host: host, dir: dir, bindings: base.Bindings, pb: pb, prepared: prepared}
}
func (x *membershipIssuanceFixture) open(t *testing.T) (*nextpinlocal.Store, *nextissuancelocal.Service, *nexttrust.CandidatePinReceipt) {
	t.Helper()
	pin, err := nextpinlocal.Open(x.dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = pin.Close() })
	svc, err := nextissuancelocal.NewMembership(pin, x.host, testControlRepo, testDataRepo, x.bindings, *x.pb)
	if err != nil {
		t.Fatal(err)
	}
	reader, err := nextfixtureoci.NewLocalReader(x.host, testControlRepo, testDataRepo, x.bindings, x.pb.Roots)
	if err != nil {
		t.Fatal(err)
	}
	prior, err := nexttrust.VerifyCandidateGenesisPin(t.Context(), reader, &x.a.first.input.Initial, &x.a.first.input.InitialCoverage, x.a.first.budget.Fixture)
	if err != nil {
		t.Fatal(err)
	}
	return pin, svc, prior
}
func (x *membershipIssuanceFixture) setFault(t *testing.T, index int, method string, after bool) {
	t.Helper()
	locs := []nexttrust.CandidateFixtureLocator{x.plan.Cut.Anchor, x.plan.Cut.Snapshot, x.plan.Cut.Coverage}
	e, err := nexttrust.EncodeCandidateOCIFixtureRoot(&x.plan.Bundles[index], &locs[index], x.pb.Roots)
	if err != nil {
		t.Fatal(err)
	}
	x.fault.mu.Lock()
	defer x.fault.mu.Unlock()
	x.fault.method = method
	x.fault.path = "/v2/" + fixtureOCIRepository(&locs[index]) + "/manifests/" + e.Manifest.Digest.String()
	x.fault.after = after
	x.fault.enabled = true
}
func TestCandidateMembershipIssuanceRecoveryBoundaries(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name, method string
		index        int
		after        bool
	}{
		{"before-snapshot", http.MethodPut, 1, false}, {"after-coverage", http.MethodPut, 2, true}, {"after-anchor", http.MethodPut, 0, true}, {"fresh-readback", http.MethodGet, 0, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			x := newMembershipIssuanceFixture(t)
			pin, svc, prior := x.open(t)
			x.setFault(t, tc.index, tc.method, tc.after)
			ctx := t.Context()
			initial := &x.a.first.input.Initial
			coverage := &x.a.first.input.InitialCoverage
			b := x.a.first.budget.Fixture
			if got, err := svc.BeginMembership(ctx, x.prepared, initial, coverage, prior, &x.change, b, 1); got != nil || err == nil {
				t.Fatal(got, err)
			}
			hits, accepted := x.fault.disable()
			if hits == 0 || tc.after && accepted == 0 {
				t.Fatal(hits, accepted)
			}
			state, err := pin.Read(ctx)
			if err != nil || state.Value.Sequence != 0 || state.LocalGeneration != 1 {
				t.Fatal(state, err)
			}
			pending, err := pin.ReadIssuance(ctx)
			wire, e := x.prepared.Wire()
			if err != nil || e != nil || !bytes.Equal(pending.Wire(), wire) {
				t.Fatal(err, e)
			}
			if err = pin.Close(); err != nil {
				t.Fatal(err)
			}
			pin, svc, prior = x.open(t)
			// Explicit original approval is supplied again; the local outbox
			// is no authority to replay a different approval.
			bad := x.change
			approval := *bad.Join
			approval.ExpectedDevice[0] ^= 1
			bad.Participant = approval.ExpectedDevice
			bad.Join = &approval
			counts := x.fault.r.publicationCounts()
			if got, err := svc.ResumeMembership(ctx, initial, coverage, prior, &bad, b, 1); got != nil || !errors.Is(err, artifact.ErrAuthority) {
				t.Fatal(got, err)
			}
			if got, err := svc.ResumeMembership(ctx, initial, coverage, &nexttrust.CandidatePinReceipt{}, &x.change, b, 1); got != nil || !errors.Is(err, artifact.ErrInvalid) {
				t.Fatal(got, err)
			}
			if x.fault.r.publicationCounts() != counts {
				t.Fatal("bad intent or raw pin wrote")
			}
			completion, err := svc.ResumeMembership(ctx, initial, coverage, prior, &x.change, b, 1)
			if err != nil || completion.Pin.Value.Sequence != 1 || completion.Pin.LocalGeneration != 2 {
				t.Fatal(completion, err)
			}
			v, err := completion.Receipt.MembershipValue()
			if err != nil || v != completion.Pin.Value {
				t.Fatal(v, err)
			}
			if _, err = pin.ReadIssuance(ctx); !errors.Is(err, nextpinlocal.ErrNoCandidateIssuance) {
				t.Fatal(err)
			}
			counts = x.fault.r.publicationCounts()
			if got, err := svc.BeginMembership(ctx, x.prepared, initial, coverage, prior, &x.change, b, 2); err != nil || got.Pin.Value != v || got.Pin.LocalGeneration != 2 {
				t.Fatal(got, err)
			}
			if counts != x.fault.r.publicationCounts() {
				t.Fatal("completed exact retry wrote")
			}
		})
	}
}
