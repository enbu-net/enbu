package nexttrust

import (
	"context"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
	"github.com/enbu-net/enbu/pkg/signing"
)

type candidateScaleAdmissionIntent struct {
	approval CandidateReaderApproval
	slot     uint64
	person   nextwire.PersonID
	commits  []CandidateFixtureLocator
	existing *candidateDeviceAdmissionSelection
}
type candidateScaleAdmissionPlan struct {
	Cut                                                   CandidateFixtureCut
	Bundles                                               []CandidateFixtureBundle
	Participant                                           nextwire.DeviceID
	Approval                                              nextwire.ApprovalID
	Generation                                            uint64
	TreeReads, TreeIntroduced, RosterChanged, SeatChanged int
}

// This isolated explicit-path scale candidate composes verified join,
// tree/page editing and exact data/history roots. It emits introduced
// control objects only; retained ownership must be independently
// resolved from actually verified prior roots, not global lookup.
func candidateAuthorScaleAdmission(ctx context.Context, reader candidateObjectReader, old *candidateMembershipContext, initial *CandidateFixtureInput, intent *candidateScaleAdmissionIntent, signer signing.Signer, b CandidateFirstCutBudget) (*candidateScaleAdmissionPlan, error) {
	s := old.scope
	if s.trust.device != s.trust.grant.body.Authority || !signer.Public().Equal(s.trust.card.Key) || s.membership == nil || old.rekey.pending() {
		return nil, artifact.ErrAuthority
	}
	if err := candidateScaleAdmissionCommitBudget(intent, b.Fixture.Replay); err != nil {
		return nil, err
	}
	join, wire, err := candidateVerifyAuthorityJoin(ctx, reader, s.trust, initial.Identity, &intent.approval, b.Fixture)
	if err != nil {
		return nil, err
	}
	if old.retiredScaleDevices[join.Device] {
		return nil, ErrHandoverUnsupported
	}
	if intent.existing != nil {
		return candidateAuthorScaleDeviceAdmission(ctx, reader, old, intent, join, wire, signer, b)
	}
	if s.membership.hasDevice(join.Device) || s.membership.hasLeaf(intent.slot) {
		return nil, ErrCandidateMembershipTransition
	}
	member, err := candidateMakeReaderPerson(intent.person, intent.approval.Name, join.Device)
	if err != nil {
		return nil, err
	}
	member.Leaf = &intent.slot
	leaf, leafID, pub, err := candidateAuthorNewLeaf(s.trust.anchor.body, &member, &join.Request.Card, s.trust.device, join.Device, b.Fixture)
	if err != nil {
		return nil, err
	}
	edit := &candidateTreePathEdit{slot: intent.slot, add: &candidateTreeAuthorChild{slot: intent.slot & 3, id: leafID, pub: pub}, leafWire: leaf}
	tree, err := candidateEditAuthenticatedTree(ctx, reader, s, edit, b.Fixture)
	if err != nil {
		return nil, err
	}
	defer tree.close()
	return candidateSealScaleAdmission(ctx, reader, old, intent, &member, wire, join.Device, tree, signer, b)
}
func candidateSealScaleAdmission(ctx context.Context, reader candidateObjectReader, old *candidateMembershipContext, intent *candidateScaleAdmissionIntent, member *nextwire.RosterPerson, cardWire []byte, device nextwire.DeviceID, tree *candidateTreePathPlan, signer signing.Signer, b CandidateFirstCutBudget) (*candidateScaleAdmissionPlan, error) {
	s := old.scope
	prev := s.trust.anchor
	if prev.body.Seq >= CandidateBoundedHistoryLimit {
		return nil, nextwire.ErrPayloadBudget
	}
	keys := prev.body.Keys
	keys.Generation++
	keys.Tree = tree.root
	keys.Skips = candidateExpectedSkips(old.anchors, prev.body.Seq+1)
	cut := &nextwire.Anchor{Workspace: prev.body.Workspace, Scope: prev.body.Scope, Grant: prev.grant.ref, Seq: prev.body.Seq + 1, Previous: &prev.ref, Horizon: &prev.ref, Keys: keys}
	key, err := candidateScopeKey(tree.secret, cut.Workspace, cut.Scope, cut.Keys.Generation)
	if err != nil {
		return nil, err
	}
	defer clear(key)
	rosterEdit := &candidateRosterPageEdit{mode: CandidateMembershipReaderAdmission, person: member.ID, device: device, added: member}
	approval := member.Devices[0].Approval
	if intent.existing != nil {
		approval = member.Devices[len(member.Devices)-1].Approval
		rosterEdit = intent.deviceEdit(device, approval)
	}
	roster, err := candidateAuthorRosterPageEdit(ctx, reader, s, rosterEdit, cut, key, b.Fixture)
	if err != nil {
		return nil, err
	}
	seatEdit := &candidateSeatPageEdit{mode: rosterEdit.mode, device: device, leaf: intent.slot}
	seat, err := candidateAuthorSeatPageEdit(ctx, reader, s, seatEdit, cut, b.Fixture)
	if err != nil {
		return nil, err
	}
	cut.Keys.Roster = roster.index
	cut.Keys.Seats = seat.index
	paths, pathID, err := candidateAdmissionPaths(ctx, reader, s, tree, intent.slot, cut, b.Fixture)
	if err != nil {
		return nil, err
	}
	cut.Keys.Paths = pathID
	control := make([][]byte, 0, len(tree.introduced)+len(roster.introduced)+len(seat.introduced)+len(paths)+1)
	control = append(control, cardWire)
	control = append(control, paths...)
	control = append(control, tree.introduced...)
	control = append(control, roster.introduced...)
	control = append(control, seat.introduced...)
	change := &CandidateMembershipChange{Mode: CandidateMembershipReaderAdmission, Participant: device, Join: &intent.approval, Commits: intent.commits}
	snap, cov, _, err := candidateAuthorMembershipDataMode(ctx, reader, old, change, cut, key, b, intent.existing == nil)
	if err != nil {
		return nil, err
	}
	plan, err := candidateSealGenericMembership(ctx, s, cut, control, snap, cov, signer, b)
	if err != nil {
		return nil, err
	}
	return &candidateScaleAdmissionPlan{Cut: plan.Cut, Bundles: plan.Bundles, Participant: device, Approval: approval, Generation: cut.Keys.Generation, TreeReads: tree.reads, TreeIntroduced: len(tree.introduced), RosterChanged: roster.changedPages, SeatChanged: seat.changedPages}, nil
}

func candidateAdmissionPaths(ctx context.Context, reader candidateObjectReader, s *candidateAuthenticatedScope, tree *candidateTreePathPlan, slot uint64, cut *nextwire.Anchor, b CandidateFixtureBudget) ([][]byte, nextwire.ObjectID, error) {
	if s.trust.pathMode == CandidateFixturePositionalIndexedPath {
		return candidateAuthorPositionalAdmission(ctx, reader, s, tree, slot, b)
	}
	if s.trust.pathMode != CandidateFixtureDirectPath {
		return nil, nextwire.ObjectID{}, ErrHandoverUnsupported
	}
	plain, err := artifact.EncodeBounded([]any{[]any{}, []any{}}, b.Payload.MaxBytes)
	if err != nil {
		return nil, nextwire.ObjectID{}, err
	}
	paths, id, err := nextwire.EncodePack(cut.Workspace, cut.Scope, nextwire.PathIndex, plain, b.MaxPackBytes)
	if err != nil {
		return nil, nextwire.ObjectID{}, err
	}
	return [][]byte{paths}, id, nil
}

func candidateScaleAdmissionCommitBudget(in *candidateScaleAdmissionIntent, b ReplayBudget) error {
	if in == nil {
		return artifact.ErrInvalid
	}
	return candidateScaleAdmissionCommitCount(len(in.commits), in.existing != nil, b)
}
func candidateScaleAdmissionCommitCount(n int, existing bool, b ReplayBudget) error {
	if n > b.MaxCommits {
		return nextwire.ErrPayloadBudget
	}
	if existing && n > 1 {
		return ErrHandoverUnsupported
	}
	return nil
}
