package nexttrust

import (
	"context"
	"maps"
	"slices"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
)

func candidateOpenMembershipPrior(ctx context.Context, reader candidateObjectReader, initial *CandidateFixtureInput, coverage *CandidateFixtureLocator, prior *CandidatePinReceipt, b CandidateFixtureBudget) (*candidateMembershipContext, error) {
	if initial.Identity == nil || initial.PathMode != CandidateFixtureDirectPath || len(initial.Commits) != 0 || initial.Cut != nil || len(initial.MaterialReads) != 0 {
		return nil, artifact.ErrInvalid
	}
	t, err := checkCandidateInitialTrust(ctx, reader, initial, b)
	if err != nil {
		return nil, err
	}
	if err = candidateGenesisSingleOwner(ctx, reader, t, &initial.Root, b); err != nil {
		return nil, err
	}
	gen := t.anchor
	v := CandidatePinValue{Workspace: gen.body.Workspace, Scope: gen.body.Scope, Device: t.device, Root: t.grant.root.ref, Grant: t.grant.ref, Anchor: gen.ref, Term: t.grant.body.Term}
	if !sameCandidatePinIdentity(&prior.value, &v) {
		return nil, ErrCandidatePinIdentity
	}
	if prior.proof == candidatePinGenesis {
		if prior.value != v {
			return nil, ErrCandidatePinIdentity
		}
		return candidateOpenMembershipGenesis(ctx, reader, initial, coverage, t, b)
	}
	p := prior.membership
	if p == nil || p.anchors[0] != gen.ref {
		return nil, artifact.ErrInvalid
	}
	wire, err := candidateRecord(ctx, reader, &prior.cut.Anchor, CandidateFixtureAnchorControl, b.MaxRecordBytes)
	if err != nil {
		return nil, err
	}
	a, err := CheckAnchor(t.grant, prior.value.Anchor, wire, t.cardWire, b.MaxRecordBytes)
	if err != nil {
		return nil, err
	}
	if a.ref != prior.value.Anchor || a.body.Seq != prior.value.Sequence || a.body.Keys.Generation != p.generation ||
		a.body.Previous == nil || *a.body.Previous != prior.prior.Anchor || a.body.Horizon == nil || !slices.Contains(p.anchors[:len(p.anchors)-1], *a.body.Horizon) || a.body.Deletions != nil ||
		!slices.Equal(a.body.Keys.Skips, candidateExpectedSkips(p.anchors, a.body.Seq)) {
		return nil, ErrLink
	}
	return candidateOpenMembershipCheckpoint(ctx, reader, initial, prior, t, a, b)
}
func candidateOpenMembershipGenesis(ctx context.Context, reader candidateObjectReader, in *CandidateFixtureInput, coverage *CandidateFixtureLocator, t *candidateInitialTrust, b CandidateFixtureBudget) (*candidateMembershipContext, error) {
	s, err := candidateOpenScope(ctx, reader, t, in.Identity, b)
	if err != nil {
		return nil, err
	}
	keep := false
	defer func() {
		if !keep {
			s.close()
		}
	}()
	if err = candidateGenesisMembership(ctx, reader, s, b); err != nil {
		return nil, err
	}
	snap, err := candidateSnapshot(ctx, reader, s, t.anchor, &in.Snapshot, b)
	if err != nil {
		return nil, err
	}
	if len(snap.candidates) != 0 {
		return nil, ErrSnapshotAuditMismatch
	}
	if err = candidateGenesisHistory(ctx, reader, s, &in.Snapshot, b); err != nil {
		return nil, err
	}
	delta, err := candidateCutCoverage(ctx, reader, s, t.anchor, coverage, b)
	if err != nil {
		return nil, err
	}
	if len(delta.Covered) != 0 || len(delta.Handles) != 0 {
		return nil, ErrCandidateCoverageMismatch
	}
	layout, err := candidateMembershipLayout(ctx, reader, s, b)
	if err != nil {
		return nil, err
	}
	keep = true
	return &candidateMembershipContext{scope: s, snapshot: snap, snapshotRoot: in.Snapshot, anchors: []nextwire.RecordRef{t.anchor.ref}, layout: layout}, nil
}
func candidateOpenMembershipCheckpoint(ctx context.Context, reader candidateObjectReader, in *CandidateFixtureInput, prior *CandidatePinReceipt, t *candidateInitialTrust, a *AnchorProof, b CandidateFixtureBudget) (*candidateMembershipContext, error) {
	now := candidateTransitionTrust(t, a, &prior.cut.Anchor, t.device)
	s, err := candidateOpenTransitionScope(ctx, reader, now, in.Identity, b)
	if err != nil {
		return nil, err
	}
	keep := false
	defer func() {
		if !keep {
			s.close()
		}
	}()
	snap, err := candidateSnapshot(ctx, reader, s, a, &prior.cut.Snapshot, b)
	if err != nil {
		return nil, err
	}
	layout, err := candidateMembershipLayout(ctx, reader, s, b)
	if err != nil {
		return nil, err
	}
	if !maps.Equal(layout.leaves, prior.membership.leaves) {
		return nil, ErrCandidateMembershipTransition
	}
	if err = prior.membership.rekey.checkSnapshot(snap); err != nil {
		return nil, err
	}
	if err = candidateCheckMembershipHistoryIndex(ctx, reader, s, &prior.cut.Snapshot, prior.membership.history, b); err != nil {
		return nil, err
	}
	keep = true
	return &candidateMembershipContext{scope: s, snapshot: snap, snapshotRoot: prior.cut.Snapshot, anchors: slices.Clone(prior.membership.anchors), history: slices.Clone(prior.membership.history), layout: layout, rekey: prior.membership.rekey.clone()}, nil
}
