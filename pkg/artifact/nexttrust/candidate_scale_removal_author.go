package nexttrust

import (
	"context"
	"slices"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
	"github.com/enbu-net/enbu/pkg/signing"
)

type candidateScaleRemovalIntent struct {
	device   nextwire.DeviceID
	approval nextwire.ApprovalID
	commits  []CandidateFixtureLocator
}
type candidateScaleRemovalPlan struct {
	Cut                                                   CandidateFixtureCut
	Bundles                                               []CandidateFixtureBundle
	Generation                                            uint64
	TreeReads, TreeIntroduced, RosterChanged, SeatChanged int
}

func candidateScaleRemovedRole(ctx context.Context, reader candidateObjectReader, s *candidateAuthenticatedScope, intent *candidateScaleRemovalIntent, b CandidateFixtureBudget) (*candidateRole, *candidateLocatedLeaf, error) {
	if s.membership == nil || intent.device == s.trust.device || intent.approval == (nextwire.ApprovalID{}) || !s.membership.hasDevice(intent.device) {
		return nil, nil, artifact.ErrAuthority
	}
	found, err := candidateFindLeaf(ctx, reader, s.trust, s.root, intent.device, b)
	if err != nil {
		return nil, nil, err
	}
	role, err := s.roleFor(ctx, reader, intent.device, found, b)
	if err != nil {
		return nil, nil, err
	}
	p := &role.person
	if p.Leaf == nil || !s.membership.hasLeaf(*p.Leaf) || *p.Leaf != found.leaf.Index || p.ID != found.leaf.Person || len(found.path) == 0 || len(p.Devices) != 1 || p.Devices[0].Device != intent.device || p.Devices[0].State != nextwire.ActiveDevice || p.Devices[0].Approval != intent.approval || !slices.Contains(p.Rights, nextwire.ReadRight) {
		return nil, nil, artifact.ErrAuthority
	}
	return role, found, nil
}
func candidateAuthorScaleRemoval(ctx context.Context, reader candidateObjectReader, old *candidateMembershipContext, intent *candidateScaleRemovalIntent, signer signing.Signer, b CandidateFirstCutBudget) (*candidateScaleRemovalPlan, error) {
	s := old.scope
	if s.trust.device != s.trust.grant.body.Authority || !signer.Public().Equal(s.trust.card.Key) || old.rekey.pending() || len(intent.commits) > 1 || s.trust.anchor.body.Seq >= CandidateBoundedHistoryLimit {
		return nil, artifact.ErrAuthority
	}
	role, found, err := candidateScaleRemovedRole(ctx, reader, s, intent, b.Fixture)
	if err != nil {
		return nil, err
	}
	if err = candidateCheckEmptyPaths(ctx, reader, s.trust, b.Fixture); err != nil {
		return nil, err
	}
	edit := &candidateTreePathEdit{slot: *role.person.Leaf, remove: found.path[len(found.path)-1].seal.Child}
	tree, err := candidateEditAuthenticatedTree(ctx, reader, s, edit, b.Fixture)
	if err != nil {
		return nil, err
	}
	defer tree.close()
	return candidateSealScaleRemoval(ctx, reader, old, intent, &role.person, tree, signer, b)
}
func candidateSealScaleRemoval(ctx context.Context, reader candidateObjectReader, old *candidateMembershipContext, intent *candidateScaleRemovalIntent, person *nextwire.RosterPerson, tree *candidateTreePathPlan, signer signing.Signer, b CandidateFirstCutBudget) (*candidateScaleRemovalPlan, error) {
	s := old.scope
	prev := s.trust.anchor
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
	rosterEdit := &candidateRosterPageEdit{mode: CandidateMembershipReaderRemoval, person: person.ID, device: intent.device, expectedApproval: intent.approval}
	roster, err := candidateAuthorRosterPageEdit(ctx, reader, s, rosterEdit, cut, key, b.Fixture)
	if err != nil {
		return nil, err
	}
	seatEdit := &candidateSeatPageEdit{mode: CandidateMembershipReaderRemoval, device: intent.device, leaf: *person.Leaf}
	seat, err := candidateAuthorSeatPageEdit(ctx, reader, s, seatEdit, cut, b.Fixture)
	if err != nil {
		return nil, err
	}
	cut.Keys.Roster = roster.index
	cut.Keys.Seats = seat.index
	// The exact previously verified empty direct-path index is retained,
	// not falsely introduced again as a new control object.
	control := make([][]byte, 0, len(tree.introduced)+len(roster.introduced)+len(seat.introduced))
	control = append(control, tree.introduced...)
	control = append(control, roster.introduced...)
	control = append(control, seat.introduced...)
	change := &CandidateMembershipChange{Mode: CandidateMembershipReaderRemoval, Participant: intent.device, ExpectedApproval: intent.approval, Commits: intent.commits}
	snap, cov, _, err := candidateAuthorMembershipData(ctx, reader, old, change, cut, key, b)
	if err != nil {
		return nil, err
	}
	plan, err := candidateSealGenericMembership(ctx, s, cut, control, snap, cov, signer, b)
	if err != nil {
		return nil, err
	}
	return &candidateScaleRemovalPlan{Cut: plan.Cut, Bundles: plan.Bundles, Generation: cut.Keys.Generation, TreeReads: tree.reads, TreeIntroduced: len(tree.introduced), RosterChanged: roster.changedPages, SeatChanged: seat.changedPages}, nil
}
