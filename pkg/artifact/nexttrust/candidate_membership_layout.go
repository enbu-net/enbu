package nexttrust

import (
	"context"
	"reflect"
	"slices"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
)

type candidateMembershipLayoutResult struct {
	people []nextwire.RosterPerson
	leaves map[nextwire.DeviceID]nextwire.ObjectID
}

// This first generic authority receipt is one fully verified direct
// tree level (up to four leaves, not a production cardinality limit).
// The exact signed roster and all seat/leaf labels must agree; unknown
// deeper layouts fail closed. Ordinary pinned reads are a separate lane.
func candidateMembershipLayout(ctx context.Context, reader candidateObjectReader, s *candidateAuthenticatedScope, b CandidateFixtureBudget) (*candidateMembershipLayoutResult, error) {
	if len(s.roster) != 1 || s.root.Level != 1 {
		return nil, ErrHandoverUnsupported
	}
	people, err := candidatePagePeople(ctx, reader, s, 0, b)
	if err != nil {
		return nil, err
	}
	if len(people) < 1 || len(people) > 4 || len(s.root.Seals) != len(people) {
		return nil, ErrHandoverUnsupported
	}
	seats, err := candidateMembershipSeats(ctx, reader, s, b)
	if err != nil {
		return nil, err
	}
	if len(seats) != len(people) {
		return nil, ErrCandidateMembershipTransition
	}
	result := &candidateMembershipLayoutResult{people: people, leaves: make(map[nextwire.DeviceID]nextwire.ObjectID, len(people))}
	seenLeaf := make(map[uint64]bool, len(people))
	cards := make([]*nextwire.DeviceCard, 0, len(people))
	for i := range people {
		p := &people[i]
		if p.Leaf == nil || len(p.Devices) != 1 || p.Devices[0].State != nextwire.ActiveDevice || !slices.Contains(p.Rights, nextwire.ReadRight) || seenLeaf[*p.Leaf] {
			return nil, ErrHandoverUnsupported
		}
		d := p.Devices[0].Device
		if result.leaves[d] != (nextwire.ObjectID{}) || seats[d] != *p.Leaf {
			return nil, ErrCandidateMembershipTransition
		}
		if _, ok := seats[d]; !ok {
			return nil, ErrCandidateMembershipTransition
		}
		found, role, err := candidateMembershipMember(ctx, reader, s, p, d, b)
		if err != nil {
			return nil, err
		}
		if err = candidateDistinctMembershipCard(cards, role.card); err != nil {
			return nil, err
		}
		cards = append(cards, role.card)
		seenLeaf[*p.Leaf] = true
		result.leaves[d] = found.path[0].seal.Child
	}
	if r := s.roles[s.trust.device]; r == nil || !slices.Contains(r.person.Rights, nextwire.WriteRight) || s.trust.device != s.trust.grant.body.Authority {
		return nil, artifact.ErrAuthority
	}
	return result, nil
}
func candidateMembershipMember(ctx context.Context, reader candidateObjectReader, s *candidateAuthenticatedScope, p *nextwire.RosterPerson, d nextwire.DeviceID, b CandidateFixtureBudget) (*candidateLocatedLeaf, *candidateRole, error) {
	found, err := candidateFindLeaf(ctx, reader, s.trust, s.root, d, b)
	if err != nil {
		return nil, nil, err
	}
	if len(found.path) != 1 || len(found.leaf.Wraps) != 1 || found.leaf.Wraps[0].Device != d || found.leaf.Person != p.ID {
		return nil, nil, ErrCandidateMembershipTransition
	}
	role, err := s.roleFor(ctx, reader, d, found, b)
	if err != nil {
		return nil, nil, err
	}
	if !reflect.DeepEqual(p, &role.person) {
		return nil, nil, ErrCandidateMembershipTransition
	}
	if err = candidateMembershipCardOwned(ctx, reader, s, d, role.card, b); err != nil {
		return nil, nil, err
	}
	return found, role, nil
}
func candidateDistinctMembershipCard(cards []*nextwire.DeviceCard, card *nextwire.DeviceCard) error {
	// A direct one-device-per-person receipt cannot distinguish rights
	// for identities sharing a signing or recipient key.
	for _, prior := range cards {
		if prior.Key.Equal(card.Key) || prior.Recipient == card.Recipient {
			return ErrHandoverUnsupported
		}
	}
	return nil
}
func candidateMembershipCardOwned(ctx context.Context, reader candidateObjectReader, s *candidateAuthenticatedScope, d nextwire.DeviceID, expected *nextwire.DeviceCard, b CandidateFixtureBudget) error {
	// Explicit current flat-root ownership, no cached card substitution.
	if d == s.trust.grant.body.Authority {
		return nil
	}
	raw, err := reader.Get(ctx, &s.trust.anchorRoot, nextwire.ObjectID(d), b.MaxRecordBytes)
	if err != nil {
		return err
	}
	card, id, err := nextwire.DecodeDeviceCard(raw, b.MaxRecordBytes)
	if err != nil {
		return err
	}
	if id != d || !card.Key.Equal(expected.Key) || card.Recipient != expected.Recipient {
		return ErrReference
	}
	return nil
}

func candidateMembershipSeats(ctx context.Context, reader candidateObjectReader, s *candidateAuthenticatedScope, b CandidateFixtureBudget) (map[nextwire.DeviceID]uint64, error) {
	t := s.trust
	a := t.anchor
	p, err := candidateFetchPack(ctx, reader, &t.anchorRoot, a, a.body.Keys.Seats, nextwire.SeatIndex, b.MaxPackBytes)
	if err != nil {
		return nil, err
	}
	refs, err := nextwire.DecodeSeatIndex(p.Payload, b.Payload.MaxBytes)
	if err != nil {
		return nil, err
	}
	if len(refs) != 1 {
		return nil, ErrHandoverUnsupported
	}
	page, err := candidateFetchPack(ctx, reader, &t.anchorRoot, a, refs[0].Page, nextwire.SeatPage, b.MaxPackBytes)
	if err != nil {
		return nil, err
	}
	seats, err := nextwire.DecodeSeatPage(page.Payload, b.Payload.MaxBytes)
	if err != nil {
		return nil, err
	}
	if len(seats) == 0 || len(seats) > 4 || refs[0].First != nextwire.DeviceSeatFence(seats[0].Device) {
		return nil, ErrReference
	}
	result := make(map[nextwire.DeviceID]uint64, len(seats))
	for _, seat := range seats {
		if seat.Leaf == nil || seat.Pause != nil {
			return nil, ErrHandoverUnsupported
		}
		if _, ok := result[seat.Device]; ok {
			return nil, ErrCandidateMembershipTransition
		}
		result[seat.Device] = *seat.Leaf
	}
	return result, nil
}
func candidateUnchangedMembershipLeaves(old, next *candidateMembershipLayoutResult, changed nextwire.DeviceID, mode CandidateMembershipMode) error {
	for id, leaf := range old.leaves {
		if id == changed && mode == CandidateMembershipReaderRemoval {
			if _, ok := next.leaves[id]; ok {
				return ErrCandidateMembershipTransition
			}
			continue
		}
		if next.leaves[id] != leaf {
			return ErrCandidateMembershipTransition
		}
	}
	if mode == CandidateMembershipReaderAdmission {
		if _, ok := old.leaves[changed]; ok {
			return ErrCandidateMembershipTransition
		}
		leaf, ok := next.leaves[changed]
		if !ok {
			return ErrCandidateMembershipTransition
		}
		for _, oldLeaf := range old.leaves {
			if leaf == oldLeaf {
				return ErrCandidateMembershipTransition
			}
		}
	}
	return nil
}
