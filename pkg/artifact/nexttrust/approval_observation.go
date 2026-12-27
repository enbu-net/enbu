package nexttrust

import (
	"slices"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
)

// ApprovalObservation is a classification of one right and device in a
// supplied plaintext page, not a re-approval, authorization, or decision
// to follow an Anchor. In particular, a changed token alone does not
// show that the Authority had a verified revocation baseline.
type ApprovalObservation uint8

const (
	ApprovalUnknown ApprovalObservation = iota
	DeviceAbsentFromSuppliedPage
	DeviceSuspended
	RightAbsent
	BaselineUnknown
	ApprovalUnchanged
	ApprovalChanged
)

// ObserveSuppliedApproval compares one device's current active-right
// observation against an explicitly supplied prior approval token. A nil
// baseline means unknown, never automatically approved. Read and write
// are checked independently. The page is structurally validated but
// unauthenticated; not finding a device proves absence only in this page,
// never roster-wide removal. No value authorizes the right or advances
// revocation state. Baseline selection (verified path vs reviewed stale
// handover) and the conflict between the roster/token and authority
// models require a separate spec decision.
func ObserveSuppliedApproval(page []byte, device nextwire.DeviceID, right nextwire.RosterRight, baseline *nextwire.ApprovalID, limit int) (ApprovalObservation, error) {
	if right != nextwire.ReadRight && right != nextwire.WriteRight {
		return ApprovalUnknown, artifact.ErrInvalid
	}
	people, err := nextwire.DecodeRosterPage(page, limit)
	if err != nil {
		return ApprovalUnknown, err
	}
	for i := range people {
		p := &people[i]
		for _, d := range p.Devices {
			if d.Device == device {
				return observeRight(p, d, right, baseline), nil
			}
		}
	}
	return DeviceAbsentFromSuppliedPage, nil
}

func observeRight(p *nextwire.RosterPerson, d nextwire.RosterDevice, right nextwire.RosterRight, baseline *nextwire.ApprovalID) ApprovalObservation {
	if d.State != nextwire.ActiveDevice {
		return DeviceSuspended
	}
	if !slices.Contains(p.Rights, right) {
		return RightAbsent
	}
	if baseline == nil {
		return BaselineUnknown
	}
	if d.Approval == *baseline {
		return ApprovalUnchanged
	}
	return ApprovalChanged
}
