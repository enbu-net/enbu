package nexttrust

import (
	"bytes"
	"context"
	"slices"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
)

// CandidateReaderRemovalInput is an explicit removal of the actually
// promoted reader/writer at its exact current approval. This is the
// narrow first removal after genesis/admission/writer-only promotion.
type CandidateReaderRemovalInput struct {
	Promotion        CandidateWriterPromotionInput
	Previous         CandidateFixtureCut
	Participant      nextwire.DeviceID
	ExpectedApproval nextwire.ApprovalID
}
type candidateRemovalAuthorBase struct {
	scope              *candidateAuthenticatedScope
	snapshot           *candidateAuthenticatedSnapshot
	genesis, admission *AnchorProof
	participant        *candidateRole
	device             nextwire.DeviceID
	history            [][]byte
	historyID          nextwire.ObjectID
	people             []nextwire.RosterPerson
}

func candidateOpenRemovalAuthor(ctx context.Context, reader candidateObjectReader, in *CandidateReaderRemovalInput, b CandidateFixtureBudget) (*candidateRemovalAuthorBase, error) {
	if in == nil {
		return nil, artifact.ErrInvalid
	}
	prior, err := candidateOpenPromotionBase(ctx, reader, &in.Promotion, b)
	if err != nil {
		return nil, err
	}
	old := prior.scope
	defer old.close()
	if prior.device != in.Participant {
		return nil, artifact.ErrAuthority
	}
	cut, err := candidateReadExactSuccessor(ctx, reader, old, &in.Previous.Anchor, b)
	if err != nil {
		return nil, err
	}
	if cut.body.Seq != 2 || cut.body.Horizon == nil || *cut.body.Horizon != old.trust.anchor.ref ||
		!slices.Equal(cut.body.Keys.Skips, []nextwire.RecordRef{old.trust.anchor.ref, prior.genesis.ref}) ||
		!candidateMembershipKeys(old.trust.anchor, cut, CandidateFixtureGrantWriter) {
		return nil, ErrCandidateMembershipTransition
	}
	t := candidateTransitionTrust(old.trust, cut, &in.Previous.Anchor, old.trust.device)
	s, err := candidateOpenTransitionScope(ctx, reader, t, in.Promotion.Admission.First.Initial.Identity, b)
	if err != nil {
		return nil, err
	}
	keep := false
	defer func() {
		if !keep {
			s.close()
		}
	}()
	base, err := candidateCheckRemovalPrior(ctx, reader, prior, s, cut, in, b)
	if err != nil {
		return nil, err
	}
	keep = true
	return base, nil
}
func candidateCheckRemovalPrior(ctx context.Context, reader candidateObjectReader, prior *candidatePromotionBase, s *candidateAuthenticatedScope, cut *AnchorProof, in *CandidateReaderRemovalInput, b CandidateFixtureBudget) (*candidateRemovalAuthorBase, error) {
	old := prior.scope
	if !sameContinuingPerson(old, s) || !bytes.Equal(old.key, s.key) || old.rootFingerprint != s.rootFingerprint {
		return nil, ErrCandidateMembershipTransition
	}
	role, err := s.roleFor(ctx, reader, in.Participant, nil, b)
	if err != nil {
		return nil, err
	}
	if len(role.person.Devices) != 1 || role.person.Devices[0].Approval != in.ExpectedApproval || !slices.Equal(role.person.Rights, []nextwire.RosterRight{nextwire.ReadRight, nextwire.WriteRight}) {
		return nil, artifact.ErrAuthority
	}
	req := &CandidateFixtureAdmissionInput{Mode: CandidateFixtureGrantWriter, Participant: in.Participant}
	if err := candidateVerifyAdmissionRolePages(ctx, reader, old, s, role, req, b); err != nil {
		return nil, err
	}
	core, err := replayEpochCore(old.trust.anchor, prior.snapshot.candidates, nil, b.Replay)
	if err != nil {
		return nil, err
	}
	checked, err := candidateVerifyProjection(ctx, reader, s, core, cut, &in.Previous, b)
	if err != nil {
		return nil, err
	}
	if cut.body.History != old.trust.anchor.body.History || cut.body.SnapshotDigest != old.trust.anchor.body.SnapshotDigest {
		return nil, ErrCandidateHistoryMismatch
	}
	if err := candidateCheckPromotionHistoryCarry(ctx, reader, prior, &in.Previous.Snapshot, b); err != nil {
		return nil, err
	}
	people, err := candidatePagePeople(ctx, reader, s, 0, b)
	if err != nil {
		return nil, err
	}
	if len(people) != 2 || len(s.roster) != 1 || s.root.Level != 1 {
		return nil, ErrHandoverUnsupported
	}
	s.membership = old.membership
	s.trust.verifiedCards[in.Participant] = role.card
	return &candidateRemovalAuthorBase{scope: s, snapshot: checked.snapshot, genesis: prior.genesis, admission: old.trust.anchor, participant: role, device: in.Participant, history: prior.history, historyID: prior.historyID, people: people}, nil
}
