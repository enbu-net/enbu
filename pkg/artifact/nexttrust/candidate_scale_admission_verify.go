package nexttrust

import (
	"bytes"
	"context"
	"maps"
	"slices"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
)

// Authority verification does not require the admitted member's private
// key. Separate recipient readback establishes actual possession.
func candidateCheckScaleAdmission(ctx context.Context, reader candidateObjectReader, old *candidateMembershipContext, initial *CandidateFixtureInput, intent *candidateScaleAdmissionIntent, loc *CandidateFixtureCut, b CandidateFixtureBudget) (*candidateMembershipContext, error) {
	s := old.scope
	prev := s.trust.anchor
	if s.trust.device != s.trust.grant.body.Authority || s.membership == nil || old.rekey.pending() || prev.body.Seq >= CandidateBoundedHistoryLimit {
		return nil, artifact.ErrAuthority
	}
	if err := candidateScaleAdmissionCommitBudget(intent, b.Replay); err != nil {
		return nil, err
	}
	join, _, err := candidateVerifyAuthorityJoin(ctx, reader, s.trust, initial.Identity, &intent.approval, b)
	if err != nil {
		return nil, err
	}
	if old.retiredScaleDevices[join.Device] {
		return nil, ErrHandoverUnsupported
	}
	if s.membership.hasDevice(join.Device) || intent.existing == nil && s.membership.hasLeaf(intent.slot) {
		return nil, ErrCandidateMembershipTransition
	}
	cut, err := candidateReadExactSuccessor(ctx, reader, s, &loc.Anchor, b)
	if err != nil {
		return nil, err
	}
	if cut.body.Horizon == nil || *cut.body.Horizon != prev.ref || !slices.Equal(cut.body.Keys.Skips, candidateExpectedSkips(old.anchors, cut.body.Seq)) || !candidateMembershipKeys(prev, cut, CandidateFixtureAddReader) {
		return nil, ErrCandidateMembershipTransition
	}
	trust := candidateTransitionTrust(s.trust, cut, &loc.Anchor, s.trust.device)
	next, err := candidateOpenTransitionScope(ctx, reader, trust, initial.Identity, b)
	if err != nil {
		return nil, err
	}
	keep := false
	defer func() {
		if !keep {
			next.close()
		}
	}()
	if !sameContinuingPerson(s, next) || bytes.Equal(s.key, next.key) || s.rootFingerprint == next.rootFingerprint {
		return nil, ErrCandidateMembershipTransition
	}
	if err = candidateCheckScaleAdmissionControl(ctx, reader, s, next, intent, join, b); err != nil {
		return nil, err
	}
	if s.trust.pathMode == CandidateFixturePositionalIndexedPath {
		if err = candidateVerifyPositionalAdmission(ctx, reader, s, next, intent.slot, join.Device, b); err != nil {
			return nil, err
		}
	}
	change := &CandidateMembershipChange{Mode: CandidateMembershipReaderAdmission, Participant: join.Device, Join: &intent.approval, Commits: intent.commits}
	proof, history, err := candidateMembershipDataMode(ctx, reader, old, next, change, loc, true, b, intent.existing == nil)
	if err != nil {
		return nil, err
	}
	if err = candidateCarryScaleAdmissionInventory(s, next, intent, join.Device); err != nil {
		return nil, err
	}
	keep = true
	return &candidateMembershipContext{scope: next, snapshot: proof.snapshot, snapshotRoot: loc.Snapshot, anchors: append(slices.Clone(old.anchors), cut.ref), scaleOwners: append(slices.Clone(old.scaleOwners), loc.Anchor), history: history, retiredScaleDevices: maps.Clone(old.retiredScaleDevices)}, nil
}

// Carry only the verified in-operation initial inventory and additions.
// This is not a durable restart proof.
func candidateCarryScaleAdmissionInventory(old, next *candidateAuthenticatedScope, intent *candidateScaleAdmissionIntent, device nextwire.DeviceID) error {
	next.membership = &candidateRosterMembership{initial: old.membership.initial, addedDevices: maps.Clone(old.membership.addedDevices), addedLeaves: maps.Clone(old.membership.addedLeaves)}
	if intent.existing != nil {
		return next.membership.addDevice(device, intent.slot)
	}
	return next.membership.add(device, intent.slot)
}

func candidateCheckScaleAdmissionControl(ctx context.Context, reader candidateObjectReader, s, next *candidateAuthenticatedScope, intent *candidateScaleAdmissionIntent, join *nextwire.UnverifiedJoinRequest, b CandidateFixtureBudget) error {
	if s.trust.pathMode == CandidateFixtureDirectPath {
		if err := candidateCheckEmptyPaths(ctx, reader, next.trust, b); err != nil {
			return err
		}
	} else if s.trust.pathMode != CandidateFixturePositionalIndexedPath {
		return ErrHandoverUnsupported
	}
	if intent.existing != nil {
		return candidateCheckScaleDeviceAdmissionControl(ctx, reader, s, next, intent, join, b)
	}
	role, err := next.roleFor(ctx, reader, join.Device, nil, b)
	if err != nil {
		return err
	}
	p := &role.person
	if p.ID != intent.person || p.Name != intent.approval.Name || p.Leaf == nil || *p.Leaf != intent.slot || !slices.Equal(p.Rights, []nextwire.RosterRight{nextwire.ReadRight}) || len(p.Devices) != 1 || p.Devices[0].Device != join.Device || p.Devices[0].State != nextwire.ActiveDevice || p.Devices[0].Approval == (nextwire.ApprovalID{}) || !role.card.Key.Equal(join.Request.Card.Key) || role.card.Recipient != join.Request.Card.Recipient {
		return artifact.ErrAuthority
	}
	if err = candidateVerifyTreeAddition(ctx, reader, s, next, candidateTreeAddition{slot: intent.slot, person: p.ID, device: join.Device}, b); err != nil {
		return err
	}
	roster := &candidateRosterPageEdit{mode: CandidateMembershipReaderAdmission, person: p.ID, device: join.Device, added: p}
	if _, err = candidateVerifyRosterPageEdit(ctx, reader, s, next, roster, b); err != nil {
		return err
	}
	seat := &candidateSeatPageEdit{mode: CandidateMembershipReaderAdmission, device: join.Device, leaf: intent.slot}
	if _, _, err = candidateVerifySeatPageEdit(ctx, reader, s, next.trust, seat, b); err != nil {
		return err
	}
	return nil
}
