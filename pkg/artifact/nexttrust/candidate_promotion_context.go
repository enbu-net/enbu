package nexttrust

import (
	"context"
	"slices"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
)

// CandidateWriterPromotionInput is explicit authority approval of an
// already admitted reader's exact current approval value. This is the
// first unchanged-generation writer-only empty cut after the actual
// signed reader admission, not a key/term change.
type CandidateWriterPromotionInput struct {
	Admission        CandidateReaderAdmissionInput
	Previous         CandidateFixtureCut
	Participant      nextwire.DeviceID
	ExpectedApproval nextwire.ApprovalID
}
type candidatePromotionBase struct {
	scope       *candidateAuthenticatedScope
	snapshot    *candidateAuthenticatedSnapshot
	genesis     *AnchorProof
	participant *candidateRole
	device      nextwire.DeviceID
	history     [][]byte
	historyID   nextwire.ObjectID
	people      []nextwire.RosterPerson
}

func candidateOpenPromotionBase(ctx context.Context, reader candidateObjectReader, in *CandidateWriterPromotionInput, b CandidateFixtureBudget) (*candidatePromotionBase, error) {
	if in == nil {
		return nil, artifact.ErrInvalid
	}
	ready, err := candidateOpenAdmissionAuthor(ctx, reader, &in.Admission, b)
	if err != nil {
		return nil, err
	}
	old := ready.base.scope
	defer old.close()
	if in.Participant != ready.join.Device {
		return nil, artifact.ErrAuthority
	}
	cut, err := candidateReadExactSuccessor(ctx, reader, old, &in.Previous.Anchor, b)
	if err != nil {
		return nil, err
	}
	if cut.body.Seq != 1 || cut.body.Horizon == nil || *cut.body.Horizon != old.trust.anchor.ref ||
		len(cut.body.Keys.Skips) != 1 || cut.body.Keys.Skips[0] != old.trust.anchor.ref ||
		!candidateMembershipKeys(old.trust.anchor, cut, CandidateFixtureAddReader) {
		return nil, ErrCandidateMembershipTransition
	}
	t := candidateTransitionTrust(old.trust, cut, &in.Previous.Anchor, old.trust.device)
	s, err := candidateOpenTransitionScope(ctx, reader, t, in.Admission.First.Initial.Identity, b)
	if err != nil {
		return nil, err
	}
	keep := false
	defer func() {
		if !keep {
			s.close()
		}
	}()
	base, err := candidateCheckPromotionPrior(ctx, reader, ready, s, cut, in, b)
	if err != nil {
		return nil, err
	}
	keep = true
	return base, nil
}
func candidateCheckPromotionPrior(ctx context.Context, reader candidateObjectReader, ready *candidateAdmissionAuthorBase, s *candidateAuthenticatedScope, cut *AnchorProof, in *CandidateWriterPromotionInput, b CandidateFixtureBudget) (*candidatePromotionBase, error) {
	old := ready.base.scope
	if !sameContinuingPerson(old, s) {
		return nil, ErrCandidateMembershipTransition
	}
	role, err := s.roleFor(ctx, reader, in.Participant, nil, b)
	if err != nil {
		return nil, err
	}
	p := &role.person
	if len(p.Devices) != 1 || p.Devices[0].Device != in.Participant || p.Devices[0].Approval != in.ExpectedApproval ||
		p.Name != in.Admission.Approval.Name || !slices.Equal(p.Rights, []nextwire.RosterRight{nextwire.ReadRight}) ||
		!role.card.Key.Equal(ready.join.Request.Card.Key) || role.card.Recipient != ready.join.Request.Card.Recipient {
		return nil, artifact.ErrAuthority
	}
	req := &CandidateFixtureAdmissionInput{Mode: CandidateFixtureAddReader, Participant: in.Participant}
	if err := candidateVerifyAdmissionRolePages(ctx, reader, old, s, role, req, b); err != nil {
		return nil, err
	}
	checked, err := candidateVerifyProjection(ctx, reader, s, ready.base.core, cut, &in.Previous, b)
	if err != nil {
		return nil, err
	}
	if err := candidateVerifyKeySeparation(ctx, reader, old, s, ready.base.snapshot, checked.snapshot, in.Participant, b); err != nil {
		return nil, err
	}
	carry, id, err := candidateAdmissionHistoryCarry(ctx, reader, ready.base, s, &in.Previous.Snapshot, b)
	if err != nil {
		return nil, err
	}
	if old.membership == nil || p.Leaf == nil {
		return nil, ErrCandidateMembershipTransition
	}
	if err := old.membership.add(in.Participant, *p.Leaf); err != nil {
		return nil, err
	}
	s.membership = old.membership
	s.trust.verifiedCards[in.Participant] = role.card
	people, err := candidatePagePeople(ctx, reader, s, 0, b)
	if err != nil {
		return nil, err
	}
	if len(people) != 2 || len(s.roster) != 1 || s.root.Level != 1 {
		return nil, ErrHandoverUnsupported
	}
	return &candidatePromotionBase{scope: s, snapshot: checked.snapshot, genesis: old.trust.anchor, participant: role, device: in.Participant, history: carry, historyID: id, people: people}, nil
}
