package nexttrust

import (
	"context"
	"errors"
	"testing"

	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
	"github.com/enbu-net/enbu/pkg/secretmem"
)

// Test-only emergency multi-person prior: fully authenticate actual initial
// roster and anchor using the existing scale fixture path. This does not
// relax the production candidate genesis single-owner contract.
func CandidateScaleRosterPriorForTest(ctx context.Context, source *CandidateFixtureOCIReader, in *CandidateScaleAdmissionForTestInput, b CandidateFixtureBudget) (*CandidateScaleAuthorityReceipt, []nextwire.ObjectID, error) {
	type evidence struct {
		prior *CandidateScaleAuthorityReceipt
		pages []nextwire.ObjectID
	}
	out, err := secretmem.Run(func() (*evidence, error) {
		r, e := source.candidateOperation()
		if e != nil {
			return nil, e
		}
		old, e := candidateOpenScaleGenesisForTest(ctx, r, in, b)
		if e != nil {
			return nil, e
		}
		defer old.scope.close()
		a := old.scope.trust.anchor
		proof, e := candidateMakeScaleAuthorityReceipt(old, map[nextwire.RecordRef]*AnchorProof{a.ref: a}, &CandidateFixtureCut{Anchor: in.Initial.Anchor, Snapshot: in.Initial.Snapshot, Coverage: in.Coverage})
		if e != nil {
			return nil, e
		}
		ev := &evidence{prior: &CandidateScaleAuthorityReceipt{proof: proof}}
		for _, ref := range old.scope.roster {
			ev.pages = append(ev.pages, ref.Page)
		}
		return ev, nil
	})
	if err != nil {
		return nil, nil, err
	}
	return out.prior, out.pages, nil
}

func TestCandidateRosterChoicesFilterAndBudget(t *testing.T) {
	t.Parallel()
	one, two, three := uint64(1), uint64(2), uint64(3)
	own := nextwire.PersonID{1}
	active := nextwire.DeviceID{2}
	suspended := nextwire.DeviceID{3}
	second := nextwire.DeviceID{4}
	people := []nextwire.RosterPerson{
		{ID: own, Name: "authority", Leaf: &one, Rights: []nextwire.RosterRight{nextwire.ReadRight, nextwire.WriteRight}, Devices: []nextwire.RosterDevice{{Device: nextwire.DeviceID{1}, State: nextwire.ActiveDevice}}},
		{ID: nextwire.PersonID{2}, Name: "reader", Leaf: &two, Rights: []nextwire.RosterRight{nextwire.ReadRight}, Devices: []nextwire.RosterDevice{{Device: active, State: nextwire.ActiveDevice}, {Device: suspended, State: nextwire.SuspendedDevice}}},
		{ID: nextwire.PersonID{3}, Name: "writer", Leaf: &three, Rights: []nextwire.RosterRight{nextwire.ReadRight, nextwire.WriteRight}, Devices: []nextwire.RosterDevice{{Device: second, State: nextwire.ActiveDevice}}},
	}
	membership := &candidateRosterMembership{addedDevices: map[nextwire.DeviceID]bool{active: true, suspended: true, second: true}, addedLeaves: map[uint64]bool{two: true, three: true}}
	out, err := candidateRosterChoices(people, own, nil, membership, 0, 1, 2)
	if err != nil || len(out.Choices) != 2 || out.Choices[0].Name != "reader" || out.Choices[0].Writer || !out.Choices[1].Writer || len(out.Choices[0].Devices) != 1 || out.Choices[0].Devices[0] != active || len(out.Choices[1].Devices) != 1 || out.Choices[1].Devices[0] != second {
		t.Fatal(out, err)
	}
	if out, err := candidateRosterChoices(people, own, nil, membership, 0, 1, 1); out != nil || !errors.Is(err, nextwire.ErrPayloadBudget) {
		t.Fatal(out, err)
	}
	if out, err := candidateRosterChoices(people, own, map[nextwire.DeviceID]bool{active: true}, membership, 0, 1, 2); out != nil || !errors.Is(err, ErrCandidateMembershipTransition) {
		t.Fatal(out, err)
	}
	delete(membership.addedLeaves, three)
	if out, err := candidateRosterChoices(people, own, nil, membership, 0, 1, 2); out != nil || !errors.Is(err, ErrCandidateMembershipTransition) {
		t.Fatal(out, err)
	}
}
