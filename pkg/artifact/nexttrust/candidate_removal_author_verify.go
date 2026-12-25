package nexttrust

import (
	"bytes"
	"context"
	"errors"
	"slices"

	agefile "filippo.io/age"
	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
	"github.com/enbu-net/enbu/pkg/secretmem"
)

type CandidateAuthoredRemovalInput struct {
	Request         CandidateReaderRemovalInput
	Cut             CandidateFixtureCut
	RemovedIdentity *agefile.HybridIdentity
}
type CandidateAuthoredRemovalObservation struct {
	OldGeneration, NewGeneration                                                                                          uint64
	OldMaterial, RetainedMaterial                                                                                         CandidateFixtureMaterialObservation
	RemovedRosterSeatDenied, RemovedLeafDenied, OldSnapshotDenied, OldCoverageDenied, OldHistoryIndexDenied, RekeyPending bool
}
type candidateImmediateRemovalProof struct {
	scope     *candidateAuthenticatedScope
	snapshot  *candidateAuthenticatedSnapshot
	history   [][]byte
	historyID nextwire.ObjectID
}

// CheckCandidateAuthoredRemoval verifies the immediate membership cut
// with actual removed identity and continuing Authority. Already known
// material remains readable (verified on both sides). Only the new
// scope/root/roster/history-index access is denied here; following
// material re-encryption is pending and separate.
func CheckCandidateAuthoredRemoval(ctx context.Context, source candidateFixtureSource, in *CandidateAuthoredRemovalInput, b CandidateFixtureBudget) (*CandidateAuthoredRemovalObservation, error) {
	if source == nil || in == nil || in.RemovedIdentity == nil {
		return nil, artifact.ErrInvalid
	}
	return secretmem.Run(func() (*CandidateAuthoredRemovalObservation, error) {
		reader, err := source.candidateOperation()
		if err != nil {
			return nil, err
		}
		base, err := candidateOpenRemovalAuthor(ctx, reader, &in.Request, b)
		if err != nil {
			return nil, err
		}
		defer base.scope.close()
		newScope, err := candidateCheckImmediateRemoval(ctx, reader, base, &in.Request, &in.Cut, b)
		if err != nil {
			return nil, err
		}
		defer newScope.scope.close()
		return candidateCheckRemovedIdentity(ctx, reader, base, newScope, in, b)
	})
}
func candidateCheckImmediateRemoval(ctx context.Context, reader candidateObjectReader, base *candidateRemovalAuthorBase, in *CandidateReaderRemovalInput, loc *CandidateFixtureCut, b CandidateFixtureBudget) (*candidateImmediateRemovalProof, error) {
	old := base.scope
	prev := old.trust.anchor
	cut, err := candidateReadExactSuccessor(ctx, reader, old, &loc.Anchor, b)
	if err != nil {
		return nil, err
	}
	if cut.body.Seq != 3 || cut.body.Horizon == nil || *cut.body.Horizon != prev.ref ||
		!slices.Equal(cut.body.Keys.Skips, []nextwire.RecordRef{prev.ref, base.admission.ref}) ||
		!candidateMembershipKeys(prev, cut, CandidateFixtureAddReader) {
		return nil, ErrCandidateMembershipTransition
	}
	t := candidateTransitionTrust(old.trust, cut, &loc.Anchor, old.trust.device)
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
	if bytes.Equal(old.key, s.key) || old.rootFingerprint == s.rootFingerprint || !sameContinuingPerson(old, s) {
		return nil, ErrCandidateMembershipTransition
	}
	if err := candidateVerifyRemovedRole(ctx, reader, old, s, base.participant, base.device, b); err != nil {
		return nil, err
	}
	if err := candidateCheckRemainingLeaf(ctx, reader, old, s, b); err != nil {
		return nil, err
	}
	core, err := replayEpochCore(prev, base.snapshot.candidates, nil, b.Replay)
	if err != nil {
		return nil, err
	}
	checked, err := candidateVerifyProjection(ctx, reader, s, core, cut, loc, b)
	if err != nil {
		return nil, err
	}
	if err := candidateRejectOtherKey(checked.snapshot.pack, old, b); err != nil {
		return nil, err
	}
	cov, err := candidateFetchPack(ctx, reader, &loc.Coverage, cut, cut.body.Coverage, nextwire.Coverage, b.MaxPackBytes)
	if err != nil {
		return nil, err
	}
	if err := candidateRejectOtherKey(cov, old, b); err != nil {
		return nil, err
	}
	carry, err := candidateCheckRemovalHistory(ctx, reader, base, s, &loc.Snapshot, b)
	if err != nil {
		return nil, err
	}
	keep = true
	return &candidateImmediateRemovalProof{scope: s, snapshot: checked.snapshot, history: carry, historyID: base.historyID}, nil
}
func candidateCheckRemainingLeaf(ctx context.Context, reader candidateObjectReader, old, s *candidateAuthenticatedScope, b CandidateFixtureBudget) error {
	if s.root.Level != 1 || len(s.root.Seals) != 1 || s.root.Seals[0].Slot != 0 {
		return ErrCandidateMembershipTransition
	}
	before, err := candidateFindLeaf(ctx, reader, old.trust, old.root, old.trust.device, b)
	if err != nil {
		return err
	}
	after, err := candidateFindLeaf(ctx, reader, s.trust, s.root, s.trust.device, b)
	if err != nil {
		return err
	}
	if len(before.path) != 1 || len(after.path) != 1 || before.path[0].seal.Child != after.path[0].seal.Child {
		return ErrCandidateMembershipTransition
	}
	return nil
}
func candidateCheckRemovalHistory(ctx context.Context, reader candidateObjectReader, base *candidateRemovalAuthorBase, s *candidateAuthenticatedScope, loc *CandidateFixtureLocator, b CandidateFixtureBudget) ([][]byte, error) {
	a := s.trust.anchor
	wire, err := reader.Get(ctx, loc, a.body.History, b.MaxPackBytes)
	if err != nil {
		return nil, err
	}
	pack, err := checkExactPack(a, a.body.History, nextwire.HistoryIndex, wire, b.MaxPackBytes)
	if err != nil {
		return nil, err
	}
	plain, err := candidateOpenPack(pack, s.key, b.Payload.MaxBytes)
	if err != nil {
		return nil, err
	}
	defer clear(plain)
	var index candidateFirstHistoryIndex
	if err := artifact.DecodeBounded(plain, &index, b.Payload.MaxBytes); err != nil {
		return nil, err
	}
	if len(index.Pages) != 1 || index.Pages[0] != base.historyID {
		return nil, ErrCandidateHistoryMismatch
	}
	if err := candidateRejectOtherKey(pack, base.scope, b); err != nil {
		return nil, err
	}
	page, err := reader.Get(ctx, loc, base.historyID, b.MaxPackBytes)
	if err != nil {
		return nil, err
	}
	if !bytes.Equal(page, base.history[1]) {
		return nil, ErrCandidateHistoryMismatch
	}
	pagePack, err := checkExactPack(a, base.historyID, nextwire.HistoryPage, page, b.MaxPackBytes)
	if err != nil {
		return nil, err
	}
	if err := candidateRejectOtherKey(pagePack, s, b); err != nil {
		return nil, err
	}
	return [][]byte{wire, page}, nil
}
func candidateCheckRemovedIdentity(ctx context.Context, reader candidateObjectReader, base *candidateRemovalAuthorBase, newScope *candidateImmediateRemovalProof, in *CandidateAuthoredRemovalInput, b CandidateFixtureBudget) (*CandidateAuthoredRemovalObservation, error) {
	old := base.scope
	oldTrust := candidateTransitionTrust(old.trust, old.trust.anchor, &in.Request.Previous.Anchor, base.device)
	removed, err := candidateOpenTransitionScope(ctx, reader, oldTrust, in.RemovedIdentity, b)
	if err != nil {
		return nil, err
	}
	defer removed.close()
	if !bytes.Equal(old.key, removed.key) || old.rootFingerprint != removed.rootFingerprint {
		return nil, ErrCandidateMembershipTransition
	}
	target := removed.roles[base.device]
	if target == nil || len(target.person.Devices) != 1 || !slices.Equal(target.person.Rights, []nextwire.RosterRight{nextwire.ReadRight, nextwire.WriteRight}) || target.person.Devices[0].Approval != in.Request.ExpectedApproval {
		return nil, artifact.ErrAuthority
	}
	oldSnap, err := candidateSnapshot(ctx, reader, removed, old.trust.anchor, &in.Request.Previous.Snapshot, b)
	if err != nil {
		return nil, err
	}
	req := &CandidateFixtureRemovalInput{Removed: base.device, RemovedIdentity: in.RemovedIdentity}
	if err := candidateVerifyRemovedLeaf(ctx, reader, &candidateRemovalInitial{continuing: old, removed: removed}, newScope.scope, req, b); err != nil {
		return nil, err
	}
	newTrust := candidateTransitionTrust(removed.trust, newScope.scope.trust.anchor, &in.Cut.Anchor, base.device)
	if denied, err := candidateOpenTransitionScope(ctx, reader, newTrust, in.RemovedIdentity, b); !errors.Is(err, artifact.ErrAuthority) {
		if denied != nil {
			denied.close()
		}
		if err != nil {
			return nil, err
		}
		return nil, ErrCandidateMembershipTransition
	}
	return candidateVerifyRetainedRemovalMaterial(ctx, reader, base, newScope, oldSnap, &in.Request.Previous.Snapshot, &in.Cut.Snapshot, b.Material)
}
func candidateVerifyRetainedRemovalMaterial(ctx context.Context, reader candidateObjectReader, base *candidateRemovalAuthorBase, newScope *candidateImmediateRemovalProof, oldSnap *candidateAuthenticatedSnapshot, oldLoc, newLoc *CandidateFixtureLocator, b CandidateFixtureMaterialBudget) (*CandidateAuthoredRemovalObservation, error) {
	if len(oldSnap.candidates) != 1 || len(newScope.snapshot.candidates) != 1 {
		return nil, ErrCandidateMembershipTransition
	}
	old := &oldSnap.candidates[0]
	newValue := &newScope.snapshot.candidates[0]
	if old.Version != newValue.Version {
		return nil, ErrCandidateMembershipTransition
	}
	known, err := candidateTransitionMaterial(ctx, reader, old, base.scope.trust.anchor, oldLoc, &b)
	if err != nil {
		return nil, err
	}
	retained, err := candidateTransitionMaterial(ctx, reader, newValue, newScope.scope.trust.anchor, newLoc, &b)
	if err != nil {
		return nil, err
	}
	if known.Digest != retained.Digest || known.VerifiedBytes != retained.VerifiedBytes {
		return nil, ErrCandidateMaterialDigest
	}
	return &CandidateAuthoredRemovalObservation{OldGeneration: base.scope.trust.anchor.body.Keys.Generation, NewGeneration: newScope.scope.trust.anchor.body.Keys.Generation, OldMaterial: *known, RetainedMaterial: *retained, RemovedRosterSeatDenied: true, RemovedLeafDenied: true, OldSnapshotDenied: true, OldCoverageDenied: true, OldHistoryIndexDenied: true, RekeyPending: true}, nil
}
