package nexttrust

import (
	"bytes"
	"context"
	"maps"
	"reflect"
	"slices"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
)

func candidateMembershipRekeyReplay(ctx context.Context, reader candidateObjectReader, old *candidateMembershipContext, change *CandidateMembershipChange, b CandidateFixtureBudget) (*replayCoreResult, []*replayRecord, error) {
	if change.Participant != (nextwire.DeviceID{}) || change.ExpectedApproval != (nextwire.ApprovalID{}) || change.Join != nil || len(change.Commits) > 1 {
		return nil, nil, artifact.ErrInvalid
	}
	if err := old.rekey.selectVersions(change.RekeyVersions); err != nil {
		return nil, nil, err
	}
	records, err := candidateCommitRecords(ctx, reader, old.scope, change.Commits, b)
	if err != nil {
		return nil, nil, err
	}
	if len(records) == 1 {
		edits := records[0].changes.Edits
		if len(edits) != 1 || edits[0].Create == nil || edits[0].Value == nil || edits[0].Value.Material.Blob != nil {
			return nil, nil, ErrHandoverUnsupported
		}
	}
	core, err := replayEpochCore(old.scope.trust.anchor, old.snapshot.candidates, records, b.Replay)
	if err != nil {
		return nil, nil, err
	}
	if len(core.applied) != len(records) {
		return nil, nil, ErrCandidateCoverageMismatch
	}
	return core, records, nil
}
func candidateCheckMembershipRekeyStep(ctx context.Context, reader candidateObjectReader, old *candidateMembershipContext, initial *CandidateFixtureInput, change *CandidateMembershipChange, loc *CandidateFixtureCut, b CandidateFixtureBudget) (*candidateMembershipContext, error) {
	s := old.scope
	prev := s.trust.anchor
	if prev.body.Seq >= CandidateBoundedHistoryLimit {
		return nil, nextwire.ErrPayloadBudget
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
	layout, err := candidateMembershipLayout(ctx, reader, next, b)
	if err != nil {
		return nil, err
	}
	if !reflect.DeepEqual(old.layout.people, layout.people) || !maps.Equal(old.layout.leaves, layout.leaves) || !bytes.Equal(s.key, next.key) || s.rootFingerprint != next.rootFingerprint {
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
	return &candidateMembershipContext{scope: next, snapshot: snap, snapshotRoot: loc.Snapshot, layout: layout, history: history, rekey: state}, nil
}
func candidateCheckMembershipRekeyProjection(ctx context.Context, reader candidateObjectReader, old *candidateMembershipContext, next *candidateAuthenticatedScope, core *replayCoreResult, snap *candidateAuthenticatedSnapshot, change *CandidateMembershipChange, loc *CandidateFixtureCut, b CandidateFixtureBudget) (*candidateMembershipRekeyState, error) {
	state := old.rekey.clone()
	projection := *core
	projection.live = slices.Clone(core.live)
	selected := make(map[nextwire.VersionID]bool, len(change.RekeyVersions))
	budget := b.Material
	for _, id := range change.RekeyVersions {
		before := candidateFindVersion(core.live, id)
		after := candidateFindVersion(snap.candidates, id)
		if before == nil || before.Value == nil || after == nil || after.Value == nil {
			return nil, ErrCandidateMembershipTransition
		}
		a, z := before.Value.Material.Blob, after.Value.Material.Blob
		if err := state.replace(id, a, z); err != nil {
			return nil, err
		}
		projected, err := candidateReplaceMaterial(&projection, id, z)
		if err != nil {
			return nil, err
		}
		projection = *projected
		if err = candidateAuditMembershipRekeyMaterial(ctx, reader, before, after, next.trust.anchor, &loc.Snapshot, &budget); err != nil {
			return nil, err
		}
		selected[id] = true
	}
	if err := candidateCheckRekeyCanonical(ctx, reader, next, &projection, snap, loc, b); err != nil {
		return nil, err
	}
	for i := range snap.candidates {
		v := &snap.candidates[i]
		if v.Previous != nil {
			return nil, ErrHandoverUnsupported
		}
		if selected[v.Version] || v.Value == nil || v.Value.Material.Blob == nil {
			continue
		}
		if _, err := candidateTransitionMaterial(ctx, reader, v, next.trust.anchor, &loc.Snapshot, &budget); err != nil {
			return nil, err
		}
	}
	if err := state.checkSnapshot(snap); err != nil {
		return nil, err
	}
	return state, nil
}
func candidateAuditMembershipRekeyMaterial(ctx context.Context, reader candidateObjectReader, old, newV *nextwire.SnapshotCandidate, cut *AnchorProof, loc *CandidateFixtureLocator, b *CandidateFixtureMaterialBudget) error {
	blob := newV.Value.Material.Blob
	if blob == nil || b.MaxRequests < 1 || uint64(len(blob.Chunks)) > b.MaxChunks/2 || blob.Size > b.MaxFetchedBytes/2 {
		return nextwire.ErrPayloadBudget
	}
	if _, err := candidateVerifyRekeyChunks(ctx, reader, old, newV, cut, loc, *b); err != nil {
		return err
	}
	b.MaxRequests--
	b.MaxChunks -= 2 * uint64(len(blob.Chunks))
	b.MaxFetchedBytes -= 2 * blob.Size
	return nil
}
func candidateCheckRekeyCanonical(ctx context.Context, reader candidateObjectReader, s *candidateAuthenticatedScope, core *replayCoreResult, snap *candidateAuthenticatedSnapshot, loc *CandidateFixtureCut, b CandidateFixtureBudget) error {
	cut := s.trust.anchor
	delta, err := candidateCutCoverage(ctx, reader, s, cut, &loc.Coverage, b)
	if err != nil {
		return err
	}
	if len(delta.Handles) != 0 || !slices.Equal(core.applied, delta.Covered) {
		return ErrCandidateCoverageMismatch
	}
	expected, err := nextwire.EncodeSnapshot(core.live, b.Payload)
	if err != nil {
		return err
	}
	defer clear(expected)
	actual, err := nextwire.EncodeSnapshot(snap.candidates, b.Payload)
	if err != nil {
		return err
	}
	defer clear(actual)
	if !bytes.Equal(expected, actual) {
		return ErrSnapshotAuditMismatch
	}
	return nil
}
