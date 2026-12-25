package nexttrust

import (
	"bytes"
	"context"
	"reflect"
	"slices"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
)

func candidateChangedPage(old, newScope *candidateAuthenticatedScope) (int, error) {
	if len(old.roster) != len(newScope.roster) {
		return 0, ErrHandoverUnsupported
	}
	changed := -1
	for i := range old.roster {
		a, b := &old.roster[i], &newScope.roster[i]
		// Inserting a randomly identified new person before the old
		// first entry legitimately changes this changed page's fence.
		// An unchanged page may never acquire a different fence.
		// Actual before/after pages and neighboring index bounds are
		// independently checked by candidatePagePeople.
		if a.Page == b.Page && a.First != b.First {
			return 0, ErrCandidateMembershipTransition
		}
		if a.Page != b.Page {
			if changed != -1 {
				return 0, ErrHandoverUnsupported
			}
			changed = i
		}
	}
	if changed < 0 {
		return 0, ErrCandidateMembershipTransition
	}
	return changed, nil
}
func candidatePagePeople(ctx context.Context, reader candidateObjectReader, s *candidateAuthenticatedScope, i int, b CandidateFixtureBudget) ([]nextwire.RosterPerson, error) {
	plain, err := s.openRosterPage(ctx, reader, &s.roster[i], b)
	if err != nil {
		return nil, err
	}
	defer clear(plain)
	people, err := nextwire.DecodeRosterPage(plain, b.Payload.MaxBytes)
	if err != nil {
		return nil, err
	}
	if err = candidateRosterFences(s.roster, i, people); err != nil {
		return nil, err
	}
	return people, nil
}
func candidateVerifyAdmissionPages(ctx context.Context, reader candidateObjectReader, old, continuing, participant *candidateAuthenticatedScope, in *CandidateFixtureAdmissionInput, b CandidateFixtureBudget) error {
	return candidateVerifyAdmissionRolePages(ctx, reader, old, continuing, participant.roles[in.Participant], in, b)
}

// The verified Authority-side role can be audited without requiring the
// other person's private identity for authoring. Independent recipient
// readback still opens that participant's actual scope separately.
func candidateVerifyAdmissionRolePages(ctx context.Context, reader candidateObjectReader, old, continuing *candidateAuthenticatedScope, role *candidateRole, in *CandidateFixtureAdmissionInput, b CandidateFixtureBudget) error {
	if role == nil {
		return artifact.ErrAuthority
	}
	page, err := candidateChangedPage(old, continuing)
	if err != nil {
		return err
	}
	if err = candidateCheckPageKeys(old, continuing, page); err != nil {
		return err
	}
	if page > 0 && old.roster[page].First != continuing.roster[page].First {
		// Decreasing a fence must not overlap the preceding unchanged
		// page. Verify that exact prior page against the new index.
		if _, err := candidatePagePeople(ctx, reader, continuing, page-1, b); err != nil {
			return err
		}
	}
	before, err := candidatePagePeople(ctx, reader, old, page, b)
	if err != nil {
		return err
	}
	after, err := candidatePagePeople(ctx, reader, continuing, page, b)
	if err != nil {
		return err
	}
	observed := &role.person
	if in.Mode == CandidateFixtureAddReader {
		if old.membership == nil || old.membership.hasDevice(in.Participant) || observed.Leaf == nil || old.membership.hasLeaf(*observed.Leaf) {
			return ErrCandidateMembershipTransition
		}
		return candidateCheckAddedPerson(before, after, observed, in.Participant)
	}
	return candidateCheckNewWriter(before, after, observed, in.Participant)
}
func candidateCheckAddedPerson(before, after []nextwire.RosterPerson, observed *nextwire.RosterPerson, id nextwire.DeviceID) error {
	if len(after) != len(before)+1 || len(observed.Devices) != 1 || observed.Devices[0].Device != id || observed.Devices[0].State != nextwire.ActiveDevice || !slices.Contains(observed.Rights, nextwire.ReadRight) {
		return ErrCandidateMembershipTransition
	}
	inserted := false
	j := 0
	for i := range after {
		p := &after[i]
		if p.ID == observed.ID {
			if inserted || !reflect.DeepEqual(p, observed) {
				return ErrCandidateMembershipTransition
			}
			inserted = true
			continue
		}
		if j >= len(before) || !reflect.DeepEqual(p, &before[j]) {
			return ErrCandidateMembershipTransition
		}
		j++
	}
	if !inserted || j != len(before) {
		return ErrCandidateMembershipTransition
	}
	return nil
}
func candidateCheckNewWriter(before, after []nextwire.RosterPerson, observed *nextwire.RosterPerson, id nextwire.DeviceID) error {
	if len(before) != len(after) || len(observed.Devices) != 1 || observed.Devices[0].Device != id || observed.Devices[0].State != nextwire.ActiveDevice {
		return ErrCandidateMembershipTransition
	}
	updated := false
	for i := range before {
		old, newPerson := &before[i], &after[i]
		if old.ID != observed.ID {
			if !reflect.DeepEqual(old, newPerson) {
				return ErrCandidateMembershipTransition
			}
			continue
		}
		if updated || !reflect.DeepEqual(newPerson, observed) || !candidateWriterOnly(old, newPerson, id) {
			return ErrCandidateMembershipTransition
		}
		updated = true
	}
	if !updated {
		return ErrCandidateMembershipTransition
	}
	return nil
}
func candidateWriterOnly(old, newPerson *nextwire.RosterPerson, id nextwire.DeviceID) bool {
	if len(old.Devices) != 1 || len(newPerson.Devices) != 1 || old.Devices[0].Device != id || old.Devices[0].State != nextwire.ActiveDevice || !slices.Contains(old.Rights, nextwire.ReadRight) || slices.Contains(old.Rights, nextwire.WriteRight) || old.Devices[0].Approval == newPerson.Devices[0].Approval {
		return false
	}
	expected := *old
	expected.Rights = append(slices.Clone(old.Rights), nextwire.WriteRight)
	expected.Devices = slices.Clone(old.Devices)
	expected.Devices[0].Approval = newPerson.Devices[0].Approval
	return reflect.DeepEqual(&expected, newPerson)
}

// All index wraps are authenticated, but only the changed plaintext page
// and selected role pages are fetched. Existing unchanged pages keep
// the same page key; the changed page cannot reuse its prior key.
func candidateCheckPageKeys(old, newScope *candidateAuthenticatedScope, changed int) error {
	for i := range old.roster {
		a, err := candidateUnwrapRosterKey(old, &old.roster[i])
		if err != nil {
			return err
		}
		b, err := candidateUnwrapRosterKey(newScope, &newScope.roster[i])
		if err != nil {
			clear(a)
			return err
		}
		same := bytes.Equal(a, b)
		clear(a)
		clear(b)
		if same == (i == changed) {
			return ErrCandidateMembershipTransition
		}
	}
	return nil
}
func candidateUnwrapRosterKey(s *candidateAuthenticatedScope, ref *nextwire.RosterRef) ([]byte, error) {
	a := s.trust.anchor
	return candidateOpenPageKey(s.key, a.body.Workspace, a.body.Scope, a.body.Keys.Generation, ref.Page, ref.Key)
}

// Within a monotonic reader-add-only fixture operation, remember each
// newly verified device/leaf after its entire cut succeeds. The initial
// complete inventory was already checked; no prior roster-page scan or
// cumulative receipt history is added. Removal/suspension is unsupported.
type candidateRosterMembership struct {
	initial      *nextwire.SuppliedRosterInventory
	addedDevices map[nextwire.DeviceID]bool
	addedLeaves  map[uint64]bool
}

func (m *candidateRosterMembership) hasDevice(id nextwire.DeviceID) bool {
	return m.initial.HasDevice(id) || m.addedDevices[id]
}
func (m *candidateRosterMembership) hasLeaf(id uint64) bool {
	return m.initial.HasLeaf(id) || m.addedLeaves[id]
}
func (m *candidateRosterMembership) add(id nextwire.DeviceID, leaf uint64) error {
	if m.hasDevice(id) || m.hasLeaf(leaf) {
		return ErrCandidateMembershipTransition
	}
	m.addedDevices[id] = true
	m.addedLeaves[leaf] = true
	return nil
}

// A separately verified same-person addition introduces a device, not a
// person or leaf. This must follow full current roster and seat checks.
func (m *candidateRosterMembership) addDevice(id nextwire.DeviceID, leaf uint64) error {
	if m.hasDevice(id) || !m.hasLeaf(leaf) {
		return ErrCandidateMembershipTransition
	}
	m.addedDevices[id] = true
	return nil
}
