package nexttrust

import (
	"context"
	"crypto/rand"
	"reflect"
	"slices"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
	"github.com/enbu-net/enbu/pkg/signing"
)

type candidateDeviceAdmissionSelection struct {
	device   nextwire.DeviceID
	approval nextwire.ApprovalID
}

func (in *candidateScaleAdmissionIntent) deviceEdit(device nextwire.DeviceID, approval nextwire.ApprovalID) *candidateRosterPageEdit {
	return &candidateRosterPageEdit{mode: candidateMembershipDeviceAdmission, person: in.person, device: device, existingDevice: in.existing.device, expectedApproval: in.existing.approval, nextApproval: approval}
}

type candidateDeviceAdmissionBase struct {
	person nextwire.RosterPerson
	leaf   nextwire.ObjectID
	cards  []candidateLeafDevice
	ids    []nextwire.DeviceID
}

// Restrict this first isolated lane to another existing active person.
// Existing authority-person replacement and suspended identities require
// their own evidence and are not silently accepted here.
func candidateSelectDeviceAdmission(ctx context.Context, r candidateObjectReader, s *candidateAuthenticatedScope, in *candidateScaleAdmissionIntent, join *nextwire.UnverifiedJoinRequest, b CandidateFixtureBudget) (*candidateDeviceAdmissionBase, error) {
	if in.existing == nil || s.membership == nil || s.membership.hasDevice(join.Device) || !s.membership.hasLeaf(in.slot) {
		return nil, ErrCandidateMembershipTransition
	}
	found, err := candidateFindLeaf(ctx, r, s.trust, s.root, in.existing.device, b)
	if err != nil {
		return nil, err
	}
	role, err := s.roleFor(ctx, r, in.existing.device, found, b)
	if err != nil {
		return nil, err
	}
	p := role.person
	if p.ID != in.person || p.Leaf == nil || *p.Leaf != in.slot || s.roles[s.trust.device] == nil || p.ID == s.roles[s.trust.device].person.ID || len(found.path) == 0 {
		return nil, artifact.ErrAuthority
	}
	out := &candidateDeviceAdmissionBase{person: p, leaf: found.path[len(found.path)-1].seal.Child}
	if err := candidateSelectActiveLeafCards(ctx, r, s, in, join, out, b); err != nil {
		return nil, err
	}
	if !candidateExactLeafDevices(found.leaf, out.ids) {
		return nil, artifact.ErrAuthority
	}
	return out, nil
}

func candidateSelectActiveLeafCards(ctx context.Context, r candidateObjectReader, s *candidateAuthenticatedScope, in *candidateScaleAdmissionIntent, join *nextwire.UnverifiedJoinRequest, out *candidateDeviceAdmissionBase, b CandidateFixtureBudget) error {
	approved := false
	for _, d := range out.person.Devices {
		if d.State != nextwire.ActiveDevice {
			return ErrHandoverUnsupported
		}
		if d.Device == in.existing.device && d.Approval == in.existing.approval {
			approved = true
		}
		seat, err := candidateSeat(ctx, r, s.trust, d.Device, b)
		if err != nil {
			return err
		}
		if seat != in.slot {
			return artifact.ErrAuthority
		}
		c, err := candidateCard(ctx, r, s.trust, d.Device, b)
		if err != nil {
			return err
		}
		if c.Key.Equal(join.Request.Card.Key) || c.Recipient == join.Request.Card.Recipient {
			return artifact.ErrAuthority
		}
		for _, prior := range out.cards {
			if prior.card.Key.Equal(c.Key) || prior.card.Recipient == c.Recipient {
				return artifact.ErrAuthority
			}
		}
		out.cards = append(out.cards, candidateLeafDevice{id: d.Device, card: c})
		out.ids = append(out.ids, d.Device)
	}
	if !approved {
		return artifact.ErrAuthority
	}
	return nil
}
func candidateAuthorScaleDeviceAdmission(ctx context.Context, r candidateObjectReader, old *candidateMembershipContext, in *candidateScaleAdmissionIntent, join *nextwire.UnverifiedJoinRequest, wire []byte, signer signing.Signer, b CandidateFirstCutBudget) (*candidateScaleAdmissionPlan, error) {
	s := old.scope
	before, err := candidateSelectDeviceAdmission(ctx, r, s, in, join, b.Fixture)
	if err != nil {
		return nil, err
	}
	var approval nextwire.ApprovalID
	if _, err = rand.Read(approval[:]); err != nil {
		return nil, err
	}
	member, err := candidateAppendApprovedDevice(&before.person, in.deviceEdit(join.Device, approval), s.membership)
	if err != nil {
		return nil, err
	}
	cards := append(slices.Clone(before.cards), candidateLeafDevice{id: join.Device, card: &join.Request.Card})
	raw, id, pub, err := candidateAuthorMultiDeviceLeaf(s.trust.anchor.body, member.ID, in.slot, cards, s.trust.device, b.Fixture)
	if err != nil {
		return nil, err
	}
	edit := &candidateTreePathEdit{slot: in.slot, remove: before.leaf, add: &candidateTreeAuthorChild{slot: in.slot & 3, id: id, pub: pub}, leafWire: raw}
	tree, err := candidateEditAuthenticatedTree(ctx, r, s, edit, b.Fixture)
	if err != nil {
		return nil, err
	}
	defer tree.close()
	return candidateSealScaleAdmission(ctx, r, old, in, member, wire, join.Device, tree, signer, b)
}
func candidateCheckScaleDeviceAdmissionControl(ctx context.Context, r candidateObjectReader, s, next *candidateAuthenticatedScope, in *candidateScaleAdmissionIntent, join *nextwire.UnverifiedJoinRequest, b CandidateFixtureBudget) error {
	before, err := candidateSelectDeviceAdmission(ctx, r, s, in, join, b)
	if err != nil {
		return err
	}
	role, err := next.roleFor(ctx, r, join.Device, nil, b)
	if err != nil {
		return err
	}
	if !role.card.Key.Equal(join.Request.Card.Key) || role.card.Recipient != join.Request.Card.Recipient {
		return artifact.ErrAuthority
	}
	p := &role.person
	at := slices.IndexFunc(p.Devices, func(d nextwire.RosterDevice) bool { return d.Device == join.Device })
	if at < 0 {
		return artifact.ErrAuthority
	}
	edit := in.deviceEdit(join.Device, p.Devices[at].Approval)
	expected, err := candidateAppendApprovedDevice(&before.person, edit, s.membership)
	if err != nil {
		return err
	}
	if !reflect.DeepEqual(expected, p) {
		return ErrCandidateMembershipTransition
	}
	target := candidateTreeReplacement{slot: in.slot, person: in.person, oldLeaf: before.leaf, before: before.ids, after: append(slices.Clone(before.ids), join.Device)}
	if err = candidateVerifyTreeReplacement(ctx, r, s, next, target, b); err != nil {
		return err
	}
	if _, err = candidateVerifyRosterPageEdit(ctx, r, s, next, edit, b); err != nil {
		return err
	}
	seat := &candidateSeatPageEdit{mode: candidateMembershipDeviceAdmission, device: join.Device, leaf: in.slot}
	_, _, err = candidateVerifySeatPageEdit(ctx, r, s, next.trust, seat, b)
	return err
}
