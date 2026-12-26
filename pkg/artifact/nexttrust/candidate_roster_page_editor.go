package nexttrust

import (
	"bytes"
	"context"
	"slices"
	"sort"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
)

const candidateRosterWriterTarget = 64

type candidateRosterPageEdit struct {
	mode                           CandidateMembershipMode
	person                         nextwire.PersonID
	device                         nextwire.DeviceID
	expectedApproval, nextApproval nextwire.ApprovalID
	existingDevice                 nextwire.DeviceID
	added                          *nextwire.RosterPerson
}
type candidateRosterPagePlan struct {
	index        nextwire.ObjectID
	introduced   [][]byte
	retained     []nextwire.ObjectID
	changedPages int
}

func candidateRosterEditIndex(refs []nextwire.RosterRef, id nextwire.PersonID) (int, error) {
	if len(refs) == 0 {
		return 0, artifact.ErrInvalid
	}
	i := sort.Search(len(refs), func(j int) bool { return bytes.Compare(refs[j].First[:], id[:]) > 0 }) - 1
	return max(0, i), nil
}
func candidateRosterEditExpected(ctx context.Context, reader candidateObjectReader, old *candidateAuthenticatedScope, edit *candidateRosterPageEdit, b CandidateFixtureBudget) (int, [][]nextwire.RosterPerson, error) {
	if edit == nil {
		return 0, nil, artifact.ErrInvalid
	}
	i, err := candidateRosterEditIndex(old.roster, edit.person)
	if err != nil {
		return 0, nil, err
	}
	before, err := candidatePagePeople(ctx, reader, old, i, b)
	if err != nil {
		return 0, nil, err
	}
	// Larger pages remain valid on wire. This first writer editor only
	// mutates its bounded target-size pages; no retroactive rejection
	// of a valid historical 65..256-person page by the reader.
	if len(before) > candidateRosterWriterTarget {
		return 0, nil, ErrHandoverUnsupported
	}
	after, err := candidateRosterEditedPeople(before, edit, old.membership)
	if err != nil {
		return 0, nil, err
	}
	if len(after) == 0 {
		if len(old.roster) == 1 {
			return 0, nil, artifact.ErrAuthority
		}
		return i, nil, nil
	}
	if len(after) <= candidateRosterWriterTarget {
		return i, [][]nextwire.RosterPerson{after}, nil
	}
	// A single insertion into the target-sized page. Both new pages
	// receive fresh encryption keys and deterministic sorted fences.
	split := len(after) / 2
	return i, [][]nextwire.RosterPerson{after[:split], after[split:]}, nil
}
func candidateRosterEditedPeople(before []nextwire.RosterPerson, edit *candidateRosterPageEdit, inventory *candidateRosterMembership) ([]nextwire.RosterPerson, error) {
	at, found := slices.BinarySearchFunc(before, edit.person, func(p nextwire.RosterPerson, id nextwire.PersonID) int { return bytes.Compare(p.ID[:], id[:]) })
	people := slices.Clone(before)
	if edit.mode == CandidateMembershipReaderAdmission {
		if found || edit.added == nil || edit.added.ID != edit.person || edit.added.Leaf == nil || len(edit.added.Devices) != 1 || edit.added.Devices[0].Device != edit.device || edit.added.Devices[0].State != nextwire.ActiveDevice || !slices.Equal(edit.added.Rights, []nextwire.RosterRight{nextwire.ReadRight}) {
			return nil, ErrCandidateMembershipTransition
		}
		// Need an independently verified complete current inventory, not
		// absence only from this one page. Initial supplied commitment or
		// a future live receipt may supply it.
		if inventory == nil || inventory.hasDevice(edit.device) || inventory.hasLeaf(*edit.added.Leaf) {
			return nil, ErrCandidateMembershipTransition
		}
		return slices.Insert(people, at, *edit.added), nil
	}
	if edit.mode == candidateMembershipDeviceAdmission {
		if !found || edit.added != nil {
			return nil, artifact.ErrAuthority
		}
		next, err := candidateAppendApprovedDevice(&people[at], edit, inventory)
		if err != nil {
			return nil, err
		}
		people[at] = *next
		return people, nil
	}
	if !found || edit.added != nil || len(people[at].Devices) != 1 || people[at].Devices[0].Device != edit.device || people[at].Devices[0].Approval != edit.expectedApproval {
		return nil, artifact.ErrAuthority
	}
	if edit.mode == CandidateMembershipReaderRemoval {
		return slices.Delete(people, at, at+1), nil
	}
	if edit.mode != CandidateMembershipWriterPromotion {
		return nil, artifact.ErrInvalid
	}
	old := people[at]
	next := old
	next.Rights = append(slices.Clone(old.Rights), nextwire.WriteRight)
	next.Devices = slices.Clone(old.Devices)
	next.Devices[0].Approval = edit.nextApproval
	if !candidateWriterOnly(&old, &next, edit.device) {
		return nil, artifact.ErrAuthority
	}
	people[at] = next
	return people, nil
}
