package nexttrust

import (
	"bytes"
	"context"
	"maps"
	"slices"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
	"github.com/enbu-net/enbu/pkg/signing"
)

// Complete a bounded selected material rekey after real scale removal.
// Unchanged signed control objects remain owned by their exact prior
// permanent roots; only the new Anchor is owned by this control root.
func candidateAuthorScaleRekey(ctx context.Context, reader candidateObjectReader, old *candidateMembershipContext, change *CandidateMembershipChange, signer signing.Signer, b CandidateFirstCutBudget) (*CandidateCutPlan, error) {
	s := old.scope
	prev := s.trust.anchor
	if s.trust.device != s.trust.grant.body.Authority || !signer.Public().Equal(s.trust.card.Key) || change.Mode != CandidateMembershipMaterialRekey || prev.body.Seq >= CandidateBoundedHistoryLimit || prev.body.Horizon == nil {
		return nil, artifact.ErrAuthority
	}
	core, records, err := candidateMembershipRekeyReplay(ctx, reader, old, change, b.Fixture)
	if err != nil {
		return nil, err
	}
	projection, err := candidatePrepareMembershipRekeyMaterial(ctx, reader, old, core, records, change, b)
	if err != nil {
		return nil, err
	}
	defer projection.close()
	keys := prev.body.Keys
	keys.Skips = candidateExpectedSkips(old.anchors, prev.body.Seq+1)
	cut := &nextwire.Anchor{Workspace: prev.body.Workspace, Scope: prev.body.Scope, Grant: prev.grant.ref, Seq: prev.body.Seq + 1, Previous: &prev.ref, Horizon: prev.body.Horizon, Keys: keys}
	snap, cov, err := candidateAuthorProjectionWithKey(projection.core, cut, s.key, b.Fixture)
	if err != nil {
		return nil, err
	}
	history, err := candidateAuthorMembershipHistory(ctx, reader, old, records, cut, s.key, b.Fixture)
	if err != nil {
		return nil, err
	}
	snapshot := make([][]byte, 0, 1+len(history)+len(projection.chunks))
	snapshot = append(snapshot, snap)
	snapshot = append(snapshot, history...)
	snapshot = append(snapshot, projection.chunks...)
	return candidateSealGenericMembership(ctx, s, cut, nil, snapshot, cov, signer, b)
}
func candidateCheckScaleRekey(ctx context.Context, reader candidateObjectReader, old *candidateMembershipContext, initial *CandidateFixtureInput, change *CandidateMembershipChange, loc *CandidateFixtureCut, b CandidateFixtureBudget) (*candidateMembershipContext, error) {
	s := old.scope
	prev := s.trust.anchor
	if s.trust.device != s.trust.grant.body.Authority || change.Mode != CandidateMembershipMaterialRekey || prev.body.Seq >= CandidateBoundedHistoryLimit {
		return nil, artifact.ErrAuthority
	}
	core, records, err := candidateMembershipRekeyReplay(ctx, reader, old, change, b)
	if err != nil {
		return nil, err
	}
	cut, err := candidateReadSuccessor(ctx, reader, s, &loc.Anchor, b)
	if err != nil {
		return nil, err
	}
	if cut.body.Horizon == nil || prev.body.Horizon == nil || *cut.body.Horizon != *prev.body.Horizon || !slices.Equal(cut.body.Keys.Skips, candidateExpectedSkips(old.anchors, cut.body.Seq)) {
		return nil, ErrLink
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
	if !sameContinuingPerson(s, next) || !bytes.Equal(s.key, next.key) || s.rootFingerprint != next.rootFingerprint {
		return nil, ErrCandidateMembershipTransition
	}
	snap, err := candidateSnapshot(ctx, reader, next, cut, &loc.Snapshot, b)
	if err != nil {
		return nil, err
	}
	state, err := candidateCheckMembershipRekeyProjection(ctx, reader, old, next, core, snap, change, loc, b)
	if err != nil {
		return nil, err
	}
	history, err := candidateCheckMembershipHistory(ctx, reader, old, next, records, loc, b)
	if err != nil {
		return nil, err
	}
	keep = true
	return &candidateMembershipContext{scope: next, snapshot: snap, snapshotRoot: loc.Snapshot, anchors: append(slices.Clone(old.anchors), cut.ref), scaleOwners: append(slices.Clone(old.scaleOwners), loc.Anchor), history: history, rekey: state, retiredScaleDevices: maps.Clone(old.retiredScaleDevices)}, nil
}
