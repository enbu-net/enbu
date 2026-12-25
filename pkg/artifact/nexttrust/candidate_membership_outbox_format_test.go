package nexttrust_test

import (
	"crypto/sha512"
	"errors"
	"slices"
	"testing"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/nexttrust"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
)

type membershipOutboxRootWire struct {
	_       struct{} `cbor:",toarray"`
	Role    nexttrust.CandidateFixtureRole
	Owner   nextwire.RecordRef
	Objects [][]byte
}
type membershipOutboxBodyWire struct {
	_           struct{} `cbor:",toarray"`
	Kind        string
	Version     uint64
	Prior, Next nexttrust.CandidatePinValue
	Roots       []membershipOutboxRootWire
}

func TestCandidateMembershipOutboxRejectsOrdinaryDowngradeAndUnusedRootObjects(t *testing.T) {
	t.Parallel()
	x := newMembershipIssuanceFixture(t)
	raw, err := x.prepared.Wire()
	if err != nil {
		t.Fatal(err)
	}
	var body membershipOutboxBodyWire
	if err = artifact.DecodeBounded(raw[sha512.Size384:], &body, 16<<20); err != nil {
		t.Fatal(err)
	}
	if body.Version != 2 {
		t.Fatal(body.Version)
	}
	body.Kind = "enbu.next.issuance.candidate"
	body.Version = 1
	downgrade, err := artifact.EncodeBounded(&body, 16<<20)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha512.Sum384(downgrade)
	if got, err := nexttrust.DecodeCandidateIssuance(append(sum[:], downgrade...), 16<<20); got != nil || !errors.Is(err, nexttrust.ErrCandidateIssuanceInventory) {
		t.Fatal(got, err)
	}
	_, _, prior := x.open(t)
	plan := *x.plan
	plan.Bundles = slices.Clone(plan.Bundles)
	// A valid actual but unrelated old signed record must not slip
	// into the multi-object pending control root just because decode
	// now recognizes membership-specific control inventories.
	extra := x.a.first.bundles[2].Objects[0]
	plan.Bundles[0].Objects = append(slices.Clone(plan.Bundles[0].Objects), extra)
	_, locs, err := nexttrust.BuildCandidateFixtureReader(plan.Bundles, nexttrust.CandidateFixtureReaderBudget{MaxRoots: 3, MaxObjects: 64, MaxBytes: 16 << 20})
	if err != nil {
		t.Fatal(err)
	}
	plan.Cut.Anchor = locs[0]
	if got, err := nexttrust.PrepareCandidateMembershipIssuance(t.Context(), x.a.source, &x.a.first.input.Initial, &x.a.first.input.InitialCoverage, prior, &x.change, &plan, x.a.first.budget.Fixture, 16<<20); got != nil || !errors.Is(err, nexttrust.ErrCandidateIssuanceInventory) {
		t.Fatal(got, err)
	}
}
