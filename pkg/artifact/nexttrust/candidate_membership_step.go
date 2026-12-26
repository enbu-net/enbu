package nexttrust

import (
	"bytes"
	"context"
	"slices"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
)

func candidateCheckMembershipStep(ctx context.Context, reader candidateObjectReader, old *candidateMembershipContext, initial *CandidateFixtureInput, change *CandidateMembershipChange, loc *CandidateFixtureCut, b CandidateFixtureBudget) (*candidateMembershipContext, error) {
	s := old.scope
	prev := s.trust.anchor
	if change.Mode == CandidateMembershipMaterialRekey {
		return candidateCheckMembershipRekeyStep(ctx, reader, old, initial, change, loc, b)
	}
	if old.rekey.pending() || change.Participant == s.trust.device || prev.body.Seq >= CandidateBoundedHistoryLimit || len(change.Commits) > 1 {
		return nil, ErrHandoverUnsupported
	}
	mode, err := candidateMembershipMode(change)
	if err != nil {
		return nil, err
	}
	cut, err := candidateReadExactSuccessor(ctx, reader, s, &loc.Anchor, b)
	if err != nil {
		return nil, err
	}
	if cut.body.Horizon == nil || *cut.body.Horizon != prev.ref || !slices.Equal(cut.body.Keys.Skips, candidateExpectedSkips(old.anchors, cut.body.Seq)) || !candidateMembershipKeys(prev, cut, mode) {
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
	layout, err := candidateMembershipLayout(ctx, reader, next, b)
	if err != nil {
		return nil, err
	}
	if !sameContinuingPerson(s, next) {
		return nil, ErrCandidateMembershipTransition
	}
	keyChanged := !bytes.Equal(s.key, next.key)
	if keyChanged != (mode == CandidateFixtureAddReader) || keyChanged != (s.rootFingerprint != next.rootFingerprint) {
		return nil, ErrCandidateMembershipTransition
	}
	if err = candidateCheckMembershipAuthorization(ctx, reader, old, next, layout, initial, change, b); err != nil {
		return nil, err
	}
	proof, history, err := candidateMembershipData(ctx, reader, old, next, change, loc, keyChanged, b)
	if err != nil {
		return nil, err
	}

	rekey := old.rekey.clone()
	if change.Mode == CandidateMembershipReaderRemoval {
		rekey, err = candidateInitialMembershipRekey(proof.snapshot)
		if err != nil {
			return nil, err
		}
	}
	keep = true
	return &candidateMembershipContext{scope: next, snapshot: proof.snapshot, snapshotRoot: loc.Snapshot, layout: layout, history: history, rekey: rekey}, nil
}
func candidateMembershipData(ctx context.Context, reader candidateObjectReader, old *candidateMembershipContext, next *candidateAuthenticatedScope, change *CandidateMembershipChange, loc *CandidateFixtureCut, keyChanged bool, b CandidateFixtureBudget) (*candidateVerifiedCut, []candidateMembershipHistoryPage, error) {
	return candidateMembershipDataMode(ctx, reader, old, next, change, loc, keyChanged, b, false)
}
func candidateMembershipDataMode(ctx context.Context, reader candidateObjectReader, old *candidateMembershipContext, next *candidateAuthenticatedScope, change *CandidateMembershipChange, loc *CandidateFixtureCut, keyChanged bool, b CandidateFixtureBudget, multiDirect bool) (*candidateVerifiedCut, []candidateMembershipHistoryPage, error) {
	records, err := candidateCommitRecords(ctx, reader, old.scope, change.Commits, b)
	if err != nil {
		return nil, nil, err
	}
	return candidateMembershipDataRecords(ctx, reader, old, next, records, loc, keyChanged, b, multiDirect)
}
func candidateMembershipDataRecords(ctx context.Context, reader candidateObjectReader, old *candidateMembershipContext, next *candidateAuthenticatedScope, records []*replayRecord, loc *CandidateFixtureCut, keyChanged bool, b CandidateFixtureBudget, multiDirect bool) (*candidateVerifiedCut, []candidateMembershipHistoryPage, error) {
	s := old.scope
	prev := s.trust.anchor
	cut := next.trust.anchor
	core, err := replayEpochCore(prev, old.snapshot.candidates, records, b.Replay)
	if err != nil {
		return nil, nil, err
	}
	if len(core.applied) != len(records) {
		return nil, nil, ErrCandidateCoverageMismatch
	}
	proof, err := candidateVerifyProjection(ctx, reader, next, core, cut, loc, b)
	if err != nil {
		return nil, nil, err
	}
	if keyChanged {
		if err = candidateRejectOtherKey(proof.snapshot.pack, s, b); err != nil {
			return nil, nil, err
		}
		if err = candidateRejectOtherKey(old.snapshot.pack, next, b); err != nil {
			return nil, nil, err
		}
		cp, err := candidateFetchPack(ctx, reader, &loc.Coverage, cut, cut.body.Coverage, nextwire.Coverage, b.MaxPackBytes)
		if err != nil {
			return nil, nil, err
		}
		if err = candidateRejectOtherKey(cp, s, b); err != nil {
			return nil, nil, err
		}
	}
	if err = candidateCheckMembershipMaterial(ctx, reader, proof, loc, b.Material); err != nil {
		return nil, nil, err
	}
	history, err := candidateCheckMembershipHistoryMode(ctx, reader, old, next, records, loc, b, multiDirect)
	if err != nil {
		return nil, nil, err
	}
	return proof, history, nil
}

func candidateMembershipMode(change *CandidateMembershipChange) (CandidateFixtureMembershipMode, error) {
	if len(change.RekeyVersions) != 0 {
		return 0, artifact.ErrInvalid
	}
	switch change.Mode {
	case CandidateMembershipReaderAdmission:
		if change.Join == nil || change.Join.ExpectedDevice != change.Participant || change.ExpectedApproval != (nextwire.ApprovalID{}) {
			return 0, artifact.ErrInvalid
		}
		return CandidateFixtureAddReader, nil
	case CandidateMembershipWriterPromotion, CandidateMembershipReaderRemoval:
		if change.Join != nil || change.ExpectedApproval == (nextwire.ApprovalID{}) {
			return 0, artifact.ErrInvalid
		}
		if change.Mode == CandidateMembershipWriterPromotion {
			return CandidateFixtureGrantWriter, nil
		}
		return CandidateFixtureAddReader, nil
	default:
		return 0, artifact.ErrInvalid
	}
}
func candidateCheckMembershipAuthorization(ctx context.Context, reader candidateObjectReader, old *candidateMembershipContext, next *candidateAuthenticatedScope, layout *candidateMembershipLayoutResult, initial *CandidateFixtureInput, change *CandidateMembershipChange, b CandidateFixtureBudget) error {
	if err := candidateUnchangedMembershipLeaves(old.layout, layout, change.Participant, change.Mode); err != nil {
		return err
	}
	previous := old.scope.roles[change.Participant]
	current := next.roles[change.Participant]
	if change.Mode == CandidateMembershipReaderAdmission {
		if previous != nil || current == nil {
			return artifact.ErrAuthority
		}
		join, _, err := candidateVerifyAuthorityJoin(ctx, reader, old.scope.trust, initial.Identity, change.Join, b)
		if err != nil {
			return err
		}
		if current.person.Name != change.Join.Name || !slices.Equal(current.person.Rights, []nextwire.RosterRight{nextwire.ReadRight}) ||
			!current.card.Key.Equal(join.Request.Card.Key) || current.card.Recipient != join.Request.Card.Recipient {
			return artifact.ErrAuthority
		}
		if err = candidateCheckPageKeys(old.scope, next, 0); err != nil {
			return err
		}
		return candidateCheckAddedPerson(old.layout.people, layout.people, &current.person, change.Participant)
	}
	if previous == nil || len(previous.person.Devices) != 1 || previous.person.Devices[0].Approval != change.ExpectedApproval {
		return artifact.ErrAuthority
	}
	if change.Mode == CandidateMembershipReaderRemoval {
		if current != nil {
			return ErrCandidateMembershipTransition
		}
		return candidateVerifyRemovedRole(ctx, reader, old.scope, next, previous, change.Participant, b)
	}
	if current == nil || len(current.person.Devices) != 1 || current.person.Devices[0].Approval == change.ExpectedApproval {
		return artifact.ErrAuthority
	}
	if err := candidateCheckPageKeys(old.scope, next, 0); err != nil {
		return err
	}
	return candidateCheckNewWriter(old.layout.people, layout.people, &current.person, change.Participant)
}
func candidateCheckMembershipMaterial(ctx context.Context, reader candidateObjectReader, proof *candidateVerifiedCut, loc *CandidateFixtureCut, b CandidateFixtureMaterialBudget) error {
	for i := range proof.snapshot.candidates {
		v := &proof.snapshot.candidates[i]
		if v.Previous != nil {
			return ErrHandoverUnsupported
		}
		if v.Value == nil || v.Value.Material.Blob == nil {
			continue
		}
		if _, err := candidateTransitionMaterial(ctx, reader, v, proof.anchor, &loc.Snapshot, &b); err != nil {
			return err
		}
	}
	return nil
}
