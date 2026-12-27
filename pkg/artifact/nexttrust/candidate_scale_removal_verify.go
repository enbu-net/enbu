package nexttrust

import (
	"bytes"
	"context"
	"errors"
	"maps"
	"slices"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
)

type candidateScaleRemovalChecked struct {
	context     *candidateMembershipContext
	changedTree []nextwire.ObjectID
}

func candidateCheckScaleRemoval(ctx context.Context, reader candidateObjectReader, old *candidateMembershipContext, initial *CandidateFixtureInput, intent *candidateScaleRemovalIntent, loc *CandidateFixtureCut, b CandidateFixtureBudget) (*candidateScaleRemovalChecked, error) {
	s := old.scope
	prev := s.trust.anchor
	if s.trust.device != s.trust.grant.body.Authority || old.rekey.pending() || len(intent.commits) > 1 || prev.body.Seq >= CandidateBoundedHistoryLimit {
		return nil, artifact.ErrAuthority
	}
	role, found, err := candidateScaleRemovedRole(ctx, reader, s, intent, b)
	if err != nil {
		return nil, err
	}
	cut, err := candidateReadExactSuccessor(ctx, reader, s, &loc.Anchor, b)
	if err != nil {
		return nil, err
	}
	if cut.body.Horizon == nil || *cut.body.Horizon != prev.ref || !slices.Equal(cut.body.Keys.Skips, candidateExpectedSkips(old.anchors, cut.body.Seq)) || !candidateMembershipKeys(prev, cut, CandidateFixtureAddReader) || cut.body.Keys.Paths != prev.body.Keys.Paths {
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
	changed, err := candidateCheckScaleRemovalControl(ctx, reader, s, next, intent, role, found, b)
	if err != nil {
		return nil, err
	}
	change := &CandidateMembershipChange{Mode: CandidateMembershipReaderRemoval, Participant: intent.device, ExpectedApproval: intent.approval, Commits: intent.commits}
	proof, history, err := candidateMembershipData(ctx, reader, old, next, change, loc, true, b)
	if err != nil {
		return nil, err
	}
	rekey, err := candidateInitialMembershipRekey(proof.snapshot)
	if err != nil {
		return nil, err
	}
	// The old inventory deliberately is not carried across a removal:
	// admission after revocation requires a distinct verified current
	// inventory baseline, rather than a stale monotonic add-only map.
	retired := maps.Clone(old.retiredScaleDevices)
	if retired == nil {
		retired = make(map[nextwire.DeviceID]bool)
	}
	retired[intent.device] = true
	keep = true
	out := &candidateMembershipContext{scope: next, snapshot: proof.snapshot, snapshotRoot: loc.Snapshot, anchors: append(slices.Clone(old.anchors), cut.ref), scaleOwners: append(slices.Clone(old.scaleOwners), loc.Anchor), history: history, rekey: rekey, retiredScaleDevices: retired}
	return &candidateScaleRemovalChecked{context: out, changedTree: changed}, nil
}
func candidateCheckScaleRemovalControl(ctx context.Context, reader candidateObjectReader, old, next *candidateAuthenticatedScope, intent *candidateScaleRemovalIntent, role *candidateRole, found *candidateLocatedLeaf, b CandidateFixtureBudget) ([]nextwire.ObjectID, error) {
	if err := candidateCheckEmptyPaths(ctx, reader, next.trust, b); err != nil {
		return nil, err
	}
	p := &role.person
	target := candidateTreeRemoval{slot: *p.Leaf, person: p.ID, device: intent.device, leaf: found.path[len(found.path)-1].seal.Child}
	changed, err := candidateVerifyTreeRemoval(ctx, reader, old, next, target, b)
	if err != nil {
		return nil, err
	}
	roster := &candidateRosterPageEdit{mode: CandidateMembershipReaderRemoval, person: p.ID, device: intent.device, expectedApproval: intent.approval}
	if _, err = candidateVerifyRosterPageEdit(ctx, reader, old, next, roster, b); err != nil {
		return nil, err
	}
	seat := &candidateSeatPageEdit{mode: CandidateMembershipReaderRemoval, device: intent.device, leaf: *p.Leaf}
	if _, _, err = candidateVerifySeatPageEdit(ctx, reader, old, next.trust, seat, b); err != nil {
		return nil, err
	}
	if _, err = candidateSeat(ctx, reader, next.trust, intent.device, b); !errors.Is(err, artifact.ErrAuthority) {
		if err != nil {
			return nil, err
		}
		return nil, ErrCandidateMembershipTransition
	}
	return changed, nil
}
