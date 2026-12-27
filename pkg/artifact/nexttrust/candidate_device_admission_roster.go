package nexttrust

import (
	"slices"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
)

// Internal same-person page operation, not accepted by the generic
// membership API. Explicit existing active device selects the person.
const candidateMembershipDeviceAdmission CandidateMembershipMode = 5

func candidateAppendApprovedDevice(old *nextwire.RosterPerson, edit *candidateRosterPageEdit, inventory *candidateRosterMembership) (*nextwire.RosterPerson, error) {
	if old == nil || edit == nil || inventory == nil || old.ID != edit.person || old.Leaf == nil ||
		!inventory.hasLeaf(*old.Leaf) || inventory.hasDevice(edit.device) ||
		edit.device == (nextwire.DeviceID{}) || edit.nextApproval == (nextwire.ApprovalID{}) ||
		!slices.Contains(old.Rights, nextwire.ReadRight) {
		return nil, ErrCandidateMembershipTransition
	}
	found := false
	for _, d := range old.Devices {
		if d.Device == edit.device || d.Approval == edit.nextApproval {
			return nil, ErrCandidateMembershipTransition
		}
		if d.Device == edit.existingDevice && d.State == nextwire.ActiveDevice && d.Approval == edit.expectedApproval {
			found = true
		}
	}
	if !found {
		return nil, artifact.ErrAuthority
	}
	next := *old
	next.Devices = append(slices.Clone(old.Devices), nextwire.RosterDevice{Device: edit.device, Approval: edit.nextApproval, State: nextwire.ActiveDevice})
	return &next, nil
}
