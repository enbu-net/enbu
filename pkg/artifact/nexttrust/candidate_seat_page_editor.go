package nexttrust

import (
	"bytes"
	"context"
	"reflect"
	"slices"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
)

const candidateSeatWriterTarget = nextwire.MaxSeatPageSeats

type candidateSeatPageEdit struct {
	mode   CandidateMembershipMode
	device nextwire.DeviceID
	leaf   uint64
}
type candidateSeatPagePlan struct {
	index        nextwire.ObjectID
	introduced   [][]byte
	retained     []nextwire.ObjectID
	changedPages int
}

func candidateReadSeatIndex(ctx context.Context, reader candidateObjectReader, t *candidateInitialTrust, b CandidateFixtureBudget) ([]nextwire.SeatRef, error) {
	p, err := candidateFetchPack(ctx, reader, &t.anchorRoot, t.anchor, t.anchor.body.Keys.Seats, nextwire.SeatIndex, b.MaxPackBytes)
	if err != nil {
		return nil, err
	}
	refs, err := nextwire.DecodeSeatIndex(p.Payload, b.Payload.MaxBytes)
	if err != nil {
		return nil, err
	}
	if len(refs) == 0 {
		return nil, artifact.ErrInvalid
	}
	return refs, nil
}
func candidateReadSeatPage(ctx context.Context, reader candidateObjectReader, t *candidateInitialTrust, refs []nextwire.SeatRef, index int, b CandidateFixtureBudget) ([]nextwire.Seat, error) {
	p, err := candidateFetchPack(ctx, reader, &t.anchorRoot, t.anchor, refs[index].Page, nextwire.SeatPage, b.MaxPackBytes)
	if err != nil {
		return nil, err
	}
	seats, err := nextwire.DecodeSeatPage(p.Payload, b.Payload.MaxBytes)
	if err != nil {
		return nil, err
	}
	if err = nextwire.CheckSeatPageFences(refs, index, seats); err != nil {
		return nil, err
	}
	return seats, nil
}
func candidateSeatEditExpected(ctx context.Context, reader candidateObjectReader, old *candidateAuthenticatedScope, edit *candidateSeatPageEdit, b CandidateFixtureBudget) ([]nextwire.SeatRef, int, [][]nextwire.Seat, error) {
	refs, err := candidateReadSeatIndex(ctx, reader, old.trust, b)
	if err != nil {
		return nil, 0, nil, err
	}
	index, ok := nextwire.FindSeatPage(refs, edit.device)
	if !ok {
		index = 0
	}
	oldPage, err := candidateReadSeatPage(ctx, reader, old.trust, refs, index, b)
	if err != nil {
		return nil, 0, nil, err
	}
	if len(oldPage) > candidateSeatWriterTarget {
		return nil, 0, nil, ErrHandoverUnsupported
	}
	after, err := candidateSeatEditedPeople(oldPage, edit, old.membership)
	if err != nil {
		return nil, 0, nil, err
	}
	if len(after) == 0 {
		if len(refs) == 1 {
			return nil, 0, nil, artifact.ErrAuthority
		}
		return refs, index, nil, nil
	}
	if len(after) <= candidateSeatWriterTarget {
		return refs, index, [][]nextwire.Seat{after}, nil
	}
	split, err := candidateSeatSplitBoundary(after)
	if err != nil {
		return nil, 0, nil, err
	}
	return refs, index, [][]nextwire.Seat{after[:split], after[split:]}, nil
}
func candidateSeatEditedPeople(before []nextwire.Seat, edit *candidateSeatPageEdit, inventory *candidateRosterMembership) ([]nextwire.Seat, error) {
	at, found := slices.BinarySearchFunc(before, edit.device, func(s nextwire.Seat, d nextwire.DeviceID) int { return bytes.Compare(s.Device[:], d[:]) })
	seats := slices.Clone(before)
	switch edit.mode {
	case CandidateMembershipReaderAdmission:
		if found || inventory == nil || inventory.hasDevice(edit.device) || inventory.hasLeaf(edit.leaf) {
			return nil, ErrCandidateMembershipTransition
		}
		leaf := edit.leaf
		return slices.Insert(seats, at, nextwire.Seat{Device: edit.device, Leaf: &leaf}), nil
	case candidateMembershipDeviceAdmission:
		if found || inventory == nil || inventory.hasDevice(edit.device) || !inventory.hasLeaf(edit.leaf) {
			return nil, ErrCandidateMembershipTransition
		}
		leaf := edit.leaf
		return slices.Insert(seats, at, nextwire.Seat{Device: edit.device, Leaf: &leaf}), nil
	case CandidateMembershipReaderRemoval:
		if !found || seats[at].Leaf == nil || *seats[at].Leaf != edit.leaf || seats[at].Pause != nil {
			return nil, artifact.ErrAuthority
		}
		return slices.Delete(seats, at, at+1), nil
	default:
		return nil, ErrHandoverUnsupported
	}
}

// A full-ID prefix collision is allowed inside one page, but not split
// across the routing fence. Choose the nearest midpoint that separates
// prefixes, or refuse when no target-sized split is representable.
func candidateSeatSplitBoundary(seats []nextwire.Seat) (int, error) {
	if len(seats) != candidateSeatWriterTarget+1 {
		return 0, ErrHandoverUnsupported
	}
	middle := len(seats) / 2
	for d := range seats {
		for _, i := range []int{middle - d, middle + d} {
			if candidateSeatBoundaryAllowed(seats, i) {
				return i, nil
			}
		}
	}
	return 0, ErrHandoverUnsupported
}
func candidateSeatBoundaryAllowed(seats []nextwire.Seat, i int) bool {
	if i < 1 || i >= len(seats) || i > candidateSeatWriterTarget || len(seats)-i > candidateSeatWriterTarget {
		return false
	}
	left, right := seats[:i], seats[i:]
	if len(left) == 0 || len(right) == 0 {
		return false
	}
	return nextwire.DeviceSeatFence(left[len(left)-1].Device) != nextwire.DeviceSeatFence(right[0].Device)
}

func candidateAuthorSeatPageEdit(ctx context.Context, reader candidateObjectReader, old *candidateAuthenticatedScope, edit *candidateSeatPageEdit, cut *nextwire.Anchor, b CandidateFixtureBudget) (*candidateSeatPagePlan, error) {
	if old == nil || edit == nil || cut == nil {
		return nil, artifact.ErrInvalid
	}
	refs, index, changed, err := candidateSeatEditExpected(ctx, reader, old, edit, b)
	if err != nil {
		return nil, err
	}
	after := make([]nextwire.SeatRef, 0, len(refs)-1+len(changed))
	out := &candidateSeatPagePlan{changedPages: len(changed)}
	for i, ref := range refs {
		if i != index {
			after = append(after, ref)
			out.retained = append(out.retained, ref.Page)
			continue
		}
		for _, seats := range changed {
			plain, err := nextwire.EncodeSeatPage(seats, b.Payload.MaxBytes)
			if err != nil {
				return nil, err
			}
			raw, id, err := nextwire.EncodePack(cut.Workspace, cut.Scope, nextwire.SeatPage, plain, b.MaxPackBytes)
			if err != nil {
				return nil, err
			}
			after = append(after, nextwire.SeatRef{First: nextwire.DeviceSeatFence(seats[0].Device), Page: id})
			out.introduced = append(out.introduced, raw)
		}
	}
	for j, page := range changed {
		if err = nextwire.CheckSeatPageFences(after, index+j, page); err != nil {
			return nil, err
		}
	}
	plain, err := nextwire.EncodeSeatIndex(after, b.Payload.MaxBytes)
	if err != nil {
		return nil, err
	}
	raw, id, err := nextwire.EncodePack(cut.Workspace, cut.Scope, nextwire.SeatIndex, plain, b.MaxPackBytes)
	if err != nil {
		return nil, err
	}
	out.index = id
	out.introduced = append(out.introduced, raw)
	return out, nil
}
func candidateVerifySeatPageEdit(ctx context.Context, reader candidateObjectReader, old *candidateAuthenticatedScope, next *candidateInitialTrust, edit *candidateSeatPageEdit, b CandidateFixtureBudget) (int, int, error) {
	refs, index, changed, err := candidateSeatEditExpected(ctx, reader, old, edit, b)
	if err != nil {
		return 0, 0, err
	}
	after, err := candidateReadSeatIndex(ctx, reader, next, b)
	if err != nil {
		return 0, 0, err
	}
	if len(after) != len(refs)-1+len(changed) {
		return 0, 0, ErrCandidateMembershipTransition
	}
	for i, ref := range after {
		if i >= index && i < index+len(changed) {
			expected := changed[i-index]
			if ref.First != nextwire.DeviceSeatFence(expected[0].Device) {
				return 0, 0, ErrCandidateMembershipTransition
			}
			actual, err := candidateReadSeatPage(ctx, reader, next, after, i, b)
			if err != nil {
				return 0, 0, err
			}
			if !reflect.DeepEqual(expected, actual) {
				return 0, 0, ErrCandidateMembershipTransition
			}
			continue
		}
		j := i
		if i >= index+len(changed) {
			j = i - len(changed) + 1
		}
		if ref != refs[j] {
			return 0, 0, ErrCandidateMembershipTransition
		}
	}
	return len(changed), len(refs) - 1, nil
}
