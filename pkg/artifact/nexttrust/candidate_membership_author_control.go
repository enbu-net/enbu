package nexttrust

import (
	"bytes"
	"context"
	"crypto/hpke"
	"slices"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
)

func candidateAuthorMembershipControl(ctx context.Context, reader candidateObjectReader, old *candidateMembershipContext, updated *candidateMembershipAuthorChange, cut *nextwire.Anchor, secret, key []byte, b CandidateFixtureBudget) ([][]byte, error) {
	s := old.scope
	cards, err := candidateAuthorMembershipCards(ctx, reader, s, updated, b)
	if err != nil {
		return nil, err
	}
	roster, err := candidateAuthorMembershipRoster(updated.people, cut, key, b)
	if err != nil {
		return nil, err
	}
	cards = append(cards, roster...)
	out := cards
	if len(secret) == 0 {
		retained, err := candidateCopyMembershipControl(ctx, reader, s, old.layout, b)
		if err != nil {
			return nil, err
		}
		return append(out, retained...), nil
	}
	tree, err := candidateAuthorMembershipTree(ctx, reader, old, updated, cut, secret, b)
	if err != nil {
		return nil, err
	}
	seats, err := candidateAuthorMembershipSeats(updated.people, cut, b)
	if err != nil {
		return nil, err
	}
	out = append(out, tree...)
	return append(out, seats...), nil
}
func candidateAuthorMembershipCards(ctx context.Context, reader candidateObjectReader, s *candidateAuthenticatedScope, updated *candidateMembershipAuthorChange, b CandidateFixtureBudget) ([][]byte, error) {
	out := make([][]byte, 0, len(updated.people)-1)
	for i := range updated.people {
		d := updated.people[i].Devices[0].Device
		if d == s.trust.device {
			continue
		}
		if updated.join != nil && d == updated.join.Device {
			out = append(out, updated.cardWire)
			continue
		}
		raw, err := reader.Get(ctx, &s.trust.anchorRoot, nextwire.ObjectID(d), b.MaxRecordBytes)
		if err != nil {
			return nil, err
		}
		out = append(out, raw)
	}
	return out, nil
}
func candidateCopyMembershipControl(ctx context.Context, reader candidateObjectReader, s *candidateAuthenticatedScope, layout *candidateMembershipLayoutResult, b CandidateFixtureBudget) ([][]byte, error) {
	t := s.trust
	a := t.anchor
	ids := make([]nextwire.ObjectID, 0, len(layout.leaves)+3)
	ids = append(ids, a.body.Keys.Tree, a.body.Keys.Paths)
	for _, seal := range s.root.Seals {
		ids = append(ids, seal.Child)
	}
	index, err := reader.Get(ctx, &t.anchorRoot, a.body.Keys.Seats, b.MaxPackBytes)
	if err != nil {
		return nil, err
	}
	p, err := checkExactPack(a, a.body.Keys.Seats, nextwire.SeatIndex, index, b.MaxPackBytes)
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
	ids = append(ids, refs[0].Page)
	out := make([][]byte, 0, len(ids)+1)
	out = append(out, index)
	for _, id := range ids {
		raw, err := reader.Get(ctx, &t.anchorRoot, id, b.MaxPackBytes)
		if err != nil {
			return nil, err
		}
		out = append(out, raw)
	}
	return out, nil
}
func candidateAuthorMembershipTree(ctx context.Context, reader candidateObjectReader, old *candidateMembershipContext, updated *candidateMembershipAuthorChange, cut *nextwire.Anchor, secret []byte, b CandidateFixtureBudget) ([][]byte, error) {
	t := old.scope.trust
	out := make([][]byte, 0, len(updated.people)+2)
	seals := make([]candidateChildSeal, 0, len(updated.people))
	for i := range updated.people {
		p := &updated.people[i]
		raw, id, pub, err := candidateAuthorMembershipLeaf(ctx, reader, old, updated, p, cut, b)
		if err != nil {
			return nil, err
		}
		seal, err := candidateAuthorReaderSeal(cut, *p.Leaf, id, pub, secret)
		if err != nil {
			return nil, err
		}
		out = append(out, raw)
		seals = append(seals, seal)
	}
	slices.SortFunc(seals, func(a, c candidateChildSeal) int {
		if a.Slot < c.Slot {
			return -1
		}
		if a.Slot > c.Slot {
			return 1
		}
		return 0
	})
	plain, err := artifact.EncodeBounded(&candidateRootTree{Generation: cut.Keys.Generation, Level: 1, Seals: seals, MadeBy: t.device}, b.Payload.MaxBytes)
	if err != nil {
		return nil, err
	}
	tree, id, err := nextwire.EncodePack(cut.Workspace, cut.Scope, nextwire.TreeRoot, plain, b.MaxPackBytes)
	if err != nil {
		return nil, err
	}
	cut.Keys.Tree = id
	paths, err := reader.Get(ctx, &t.anchorRoot, t.anchor.body.Keys.Paths, b.MaxPackBytes)
	if err != nil {
		return nil, err
	}
	return append(out, tree, paths), nil
}
func candidateAuthorMembershipLeaf(ctx context.Context, reader candidateObjectReader, old *candidateMembershipContext, updated *candidateMembershipAuthorChange, p *nextwire.RosterPerson, cut *nextwire.Anchor, b CandidateFixtureBudget) ([]byte, nextwire.ObjectID, hpke.PublicKey, error) {
	t := old.scope.trust
	d := p.Devices[0].Device
	if updated.join != nil && d == updated.join.Device {
		return candidateAuthorNewLeaf(cut, p, &updated.join.Request.Card, t.device, d, b)
	}
	found, err := candidateFindLeaf(ctx, reader, t, old.scope.root, d, b)
	if err != nil {
		return nil, nextwire.ObjectID{}, nil, err
	}
	if len(found.path) != 1 || found.leaf.Index != *p.Leaf {
		return nil, nextwire.ObjectID{}, nil, ErrCandidateMembershipTransition
	}
	id := found.path[0].seal.Child
	raw, err := reader.Get(ctx, &t.anchorRoot, id, b.MaxPackBytes)
	if err != nil {
		return nil, nextwire.ObjectID{}, nil, err
	}
	pub, err := hpke.MLKEM768X25519().NewPublicKey(found.leaf.Public)
	if err != nil {
		return nil, nextwire.ObjectID{}, nil, err
	}
	return raw, id, pub, nil
}
func candidateAuthorMembershipSeats(people []nextwire.RosterPerson, cut *nextwire.Anchor, b CandidateFixtureBudget) ([][]byte, error) {
	seats := make([]nextwire.Seat, len(people))
	for i := range people {
		p := &people[i]
		seats[i] = nextwire.Seat{Device: p.Devices[0].Device, Leaf: p.Leaf}
	}
	slices.SortFunc(seats, func(a, c nextwire.Seat) int { return bytes.Compare(a.Device[:], c.Device[:]) })
	plain, err := nextwire.EncodeSeatPage(seats, b.Payload.MaxBytes)
	if err != nil {
		return nil, err
	}
	page, id, err := nextwire.EncodePack(cut.Workspace, cut.Scope, nextwire.SeatPage, plain, b.MaxPackBytes)
	if err != nil {
		return nil, err
	}
	idx, err := nextwire.EncodeSeatIndex([]nextwire.SeatRef{{First: nextwire.DeviceSeatFence(seats[0].Device), Page: id}}, b.Payload.MaxBytes)
	if err != nil {
		return nil, err
	}
	index, ref, err := nextwire.EncodePack(cut.Workspace, cut.Scope, nextwire.SeatIndex, idx, b.MaxPackBytes)
	if err != nil {
		return nil, err
	}
	cut.Keys.Seats = ref
	return [][]byte{page, index}, nil
}
