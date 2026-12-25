package nexttrust_test

import (
	"bytes"
	"net/http"
	"testing"

	"github.com/enbu-net/enbu/pkg/artifact/nextissuancelocal"
	"github.com/enbu-net/enbu/pkg/artifact/nextpinlocal"
	"github.com/enbu-net/enbu/pkg/artifact/nextrepo"
	"github.com/enbu-net/enbu/pkg/artifact/nexttrust"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
)

type genericMembershipIssuedStep struct {
	change nexttrust.CandidateMembershipChange
	cut    nexttrust.CandidateFixtureCut
}

func (x *genericMembershipFixture) beginMembership(t *testing.T, svc *nextissuancelocal.Service, prepared *nexttrust.VerifiedCandidateIssuance, base []nexttrust.CandidateOCIRootBinding, change *nexttrust.CandidateMembershipChange, plan *nexttrust.CandidateCutPlan) *nextissuancelocal.CandidateIssuanceCompletion {
	t.Helper()
	ctx := t.Context()
	i := &x.f.input.Initial
	coverage := &x.f.input.InitialCoverage
	b := x.f.budget.Fixture
	if !x.interrupt {
		done, err := svc.BeginMembership(ctx, prepared, i, coverage, x.prior, change, b, x.generation)
		if err != nil {
			t.Fatal(err)
		}
		return done
	}
	x.interrupt = false
	fault := &membershipIssuanceFixture{plan: plan, fault: x.fault, pb: x.pb}
	fault.setFault(t, 0, http.MethodPut, true)
	if got, err := svc.BeginMembership(ctx, prepared, i, coverage, x.prior, change, b, x.generation); got != nil || err == nil {
		t.Fatal(got, err)
	}
	if hits, accepted := x.fault.disable(); hits == 0 || accepted == 0 {
		t.Fatal(hits, accepted)
	}
	stored, err := x.pin.ReadIssuance(ctx)
	wire, e := prepared.Wire()
	if err != nil || e != nil || !bytes.Equal(stored.Wire(), wire) {
		t.Fatal(err, e)
	}
	priorValue, err := x.prior.Value()
	if err != nil {
		t.Fatal(err)
	}
	state, err := x.pin.Read(ctx)
	if err != nil || state.Value != priorValue || state.LocalGeneration != x.generation {
		t.Fatal(state, err)
	}
	x.restart(t)
	svc, err = nextissuancelocal.NewMembership(x.pin, x.host, testControlRepo, testDataRepo, base, *x.pb)
	if err != nil {
		t.Fatal(err)
	}
	done, err := svc.ResumeMembership(ctx, i, coverage, x.prior, change, b, x.generation)
	if err != nil {
		t.Fatal(err)
	}
	return done
}
func (x *genericMembershipFixture) restart(t *testing.T) {
	t.Helper()
	ctx := t.Context()
	if err := x.pin.Close(); err != nil {
		t.Fatal(err)
	}
	pin, err := nextpinlocal.Open(x.dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = pin.Close() })
	x.pin = pin
	// Reconstruct solely by actual retained public roots and original
	// explicit authority intent. No prior receipt or raw persisted pin
	// can substitute for this live proof.
	locs := make([]nexttrust.CandidateFixtureLocator, 0, len(x.bindings))
	for l := range x.bindings {
		locs = append(locs, l)
	}
	reader := x.localReader(t, locs)
	i := &x.f.input.Initial
	coverage := &x.f.input.InitialCoverage
	b := x.f.budget.Fixture
	prior, err := nexttrust.VerifyCandidateGenesisPin(ctx, reader, i, coverage, b)
	if err != nil {
		t.Fatal(err)
	}
	for idx := range x.steps {
		step := &x.steps[idx]
		prior, err = nexttrust.VerifyCandidateMembershipPin(ctx, reader, i, coverage, prior, &step.change, &step.cut, b)
		if err != nil {
			t.Fatal(idx, err)
		}
	}
	actual, err := prior.Value()
	if err != nil {
		t.Fatal(err)
	}
	persisted, err := pin.Read(ctx)
	if err != nil || persisted.Value != actual || persisted.LocalGeneration != x.generation {
		t.Fatal(persisted, actual, err)
	}
	x.prior = prior
}
func (x *genericMembershipFixture) create(t *testing.T, name string, data []byte, blob bool) *nexttrust.CandidateCreationPlan {
	t.Helper()
	source, _ := x.changeSource(t, &nexttrust.CandidateMembershipChange{})
	req := &nexttrust.CandidateCreationInput{Metadata: nextwire.Metadata{Name: name, MediaType: "application/octet-stream", Merge: nextwire.MergeOpaque, Tags: []string{}, Annotations: map[string]string{}}, Data: data, Blob: blob}
	plan, err := nextrepo.PrepareCandidateMembershipCreation(t.Context(), source, &x.f.input.Initial, &x.f.input.InitialCoverage, x.prior, x.f.device.signer, req, nexttrust.CandidateCreationBudget(x.f.budget))
	if err != nil {
		t.Fatal(err)
	}
	x.publish(t, []nexttrust.CandidateFixtureBundle{plan.Bundle}, []nexttrust.CandidateFixtureLocator{plan.Locator})
	return plan
}
func (x *genericMembershipFixture) admit(t *testing.T, m *genericMember, name string, commits []nexttrust.CandidateFixtureLocator, generation uint64) {
	t.Helper()
	change := &nexttrust.CandidateMembershipChange{Mode: nexttrust.CandidateMembershipReaderAdmission, Participant: m.join.Device, Join: &nexttrust.CandidateReaderApproval{Join: m.join.Locator, ExpectedDevice: m.join.Device, ExpectedNonce: m.join.Nonce, Name: name}, Commits: commits}
	plan := x.apply(t, change, generation)
	m.approval = plan.NewApproval
}
