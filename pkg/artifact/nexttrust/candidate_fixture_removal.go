package nexttrust

import (
	"bytes"
	"context"
	"errors"

	agefile "filippo.io/age"
	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
	"github.com/enbu-net/enbu/pkg/secretmem"
)

// CandidateFixtureRemovalInput is intentionally limited to one removed
// single-device person, one pre-removal material Commit, and one
// post-removal ordinary Commit followed by one material re-encryption cut.
type CandidateFixtureRemovalInput struct {
	Initial              CandidateFixtureInput
	Removed              nextwire.DeviceID
	RemovedIdentity      *agefile.HybridIdentity
	OldCommit, NewCommit CandidateFixtureLocator
	Removal, Rekey       CandidateFixtureCut
}
type CandidateFixtureRemovalObservation struct {
	OldGeneration, NewGeneration                                                                                               uint64
	Removal, Rekey                                                                                                             nextwire.RecordRef
	OldMaterial, RetainedMaterial, RekeyedMaterial                                                                             CandidateFixtureMaterialObservation
	RemovedSeatDenied, RemovedRosterDenied, RemovedLeafDenied, OldSnapshotKeyDenied, OldChangesKeyDenied, OldMaterialKeyDenied bool
}
type candidateRemovalInitial struct {
	continuing, removed *candidateAuthenticatedScope
	core                *replayCoreResult
	version             nextwire.VersionID
	oldMaterial         CandidateFixtureMaterialObservation
}
type candidateRemovalTransition struct {
	scope    *candidateAuthenticatedScope
	checked  *candidateVerifiedCut
	material CandidateFixtureMaterialObservation
}

// RunCandidateFixtureRemoval verifies actual authenticated same-term
// old/new key separation and one bounded re-encryption. This fixture
// cannot revoke already obtained old bytes or establish durable policy.
func RunCandidateFixtureRemoval(ctx context.Context, source candidateFixtureSource, in *CandidateFixtureRemovalInput, b CandidateFixtureBudget) (*CandidateFixtureRemovalObservation, error) {
	return secretmem.Run(func() (*CandidateFixtureRemovalObservation, error) {
		return runCandidateFixtureRemoval(ctx, source, in, b)
	})
}
func runCandidateFixtureRemoval(ctx context.Context, source candidateFixtureSource, in *CandidateFixtureRemovalInput, b CandidateFixtureBudget) (*CandidateFixtureRemovalObservation, error) {
	if source == nil || in == nil || in.RemovedIdentity == nil || in.Initial.Identity == nil || in.Removed == in.Initial.Device || len(in.Initial.Commits) != 0 || in.Initial.Cut != nil || len(in.Initial.MaterialReads) != 0 || b.Replay.MaxCommits < 1 {
		return nil, artifact.ErrInvalid
	}
	reader, err := source.candidateOperation()
	if err != nil {
		return nil, err
	}
	remaining := b.Material
	old, err := candidateRemovalBootstrap(ctx, reader, in, b, &remaining)
	if err != nil {
		return nil, err
	}
	defer old.continuing.close()
	defer old.removed.close()
	transition, err := candidateRemoveReader(ctx, reader, old, in, b, &remaining)
	if err != nil {
		return nil, err
	}
	defer transition.scope.close()
	rekey, material, err := candidateCompleteRekey(ctx, reader, old, transition, in, b, &remaining)
	if err != nil {
		return nil, err
	}
	return &CandidateFixtureRemovalObservation{OldGeneration: old.continuing.trust.anchor.body.Keys.Generation, NewGeneration: transition.scope.trust.anchor.body.Keys.Generation, Removal: transition.checked.anchor.ref, Rekey: rekey.ref, OldMaterial: old.oldMaterial, RetainedMaterial: transition.material, RekeyedMaterial: *material, RemovedSeatDenied: true, RemovedRosterDenied: true, RemovedLeafDenied: true, OldSnapshotKeyDenied: true, OldChangesKeyDenied: true, OldMaterialKeyDenied: true}, nil
}
func candidateRemovalBootstrap(ctx context.Context, reader candidateObjectReader, in *CandidateFixtureRemovalInput, b CandidateFixtureBudget, remaining *CandidateFixtureMaterialBudget) (*candidateRemovalInitial, error) {
	trust, err := checkCandidateInitialTrust(ctx, reader, &in.Initial, b)
	if err != nil {
		return nil, err
	}
	old, err := candidateOpenScope(ctx, reader, trust, in.Initial.Identity, b)
	if err != nil {
		return nil, err
	}
	keep := false
	defer func() {
		if !keep {
			old.close()
		}
	}()
	removedInput := in.Initial
	removedInput.Device = in.Removed
	removedInput.Identity = in.RemovedIdentity
	rt, err := checkCandidateInitialTrust(ctx, reader, &removedInput, b)
	if err != nil {
		return nil, err
	}
	removed, err := candidateOpenScope(ctx, reader, rt, in.RemovedIdentity, b)
	if err != nil {
		return nil, err
	}
	defer func() {
		if !keep {
			removed.close()
		}
	}()
	if !bytes.Equal(old.key, removed.key) || old.rootFingerprint != removed.rootFingerprint {
		return nil, ErrCandidateMembershipTransition
	}
	core, err := candidateRemovalOldCore(ctx, reader, old, in, b)
	if err != nil {
		return nil, err
	}
	removedCore, err := candidateRemovalOldCore(ctx, reader, removed, in, b)
	if err != nil {
		return nil, err
	}
	if len(core.live) != 1 || len(removedCore.live) != 1 || core.live[0].Version != removedCore.live[0].Version || removedCore.live[0].Value == nil || removedCore.live[0].Value.Material.Blob == nil {
		return nil, ErrCandidateMembershipTransition
	}
	v := &removedCore.live[0]
	readerMaterial, err := candidateTransitionMaterial(ctx, reader, v, rt.anchor, &in.OldCommit, remaining)
	if err != nil {
		return nil, err
	}
	keep = true
	return &candidateRemovalInitial{continuing: old, removed: removed, core: core, version: v.Version, oldMaterial: *readerMaterial}, nil
}
func candidateRemovalOldCore(ctx context.Context, reader candidateObjectReader, s *candidateAuthenticatedScope, in *CandidateFixtureRemovalInput, b CandidateFixtureBudget) (*replayCoreResult, error) {
	snap, err := candidateSnapshot(ctx, reader, s, s.trust.anchor, &in.Initial.Snapshot, b)
	if err != nil {
		return nil, err
	}
	if len(snap.candidates) != 0 {
		return nil, ErrHandoverUnsupported
	}
	commits, err := candidateCommitRecords(ctx, reader, s, []CandidateFixtureLocator{in.OldCommit}, b)
	if err != nil {
		return nil, err
	}
	return replayEpochCore(s.trust.anchor, snap.candidates, commits, b.Replay)
}
func candidateRemoveReader(ctx context.Context, reader candidateObjectReader, old *candidateRemovalInitial, in *CandidateFixtureRemovalInput, b CandidateFixtureBudget, remaining *CandidateFixtureMaterialBudget) (*candidateRemovalTransition, error) {
	prev := old.continuing.trust.anchor
	cut, err := candidateReadExactSuccessor(ctx, reader, old.continuing, &in.Removal.Anchor, b)
	if err != nil {
		return nil, err
	}
	if cut.body.Horizon == nil || *cut.body.Horizon != prev.ref || !candidateMembershipKeys(prev, cut, CandidateFixtureAddReader) {
		return nil, ErrCandidateMembershipTransition
	}
	trust := candidateTransitionTrust(old.continuing.trust, cut, &in.Removal.Anchor, old.continuing.trust.device)
	s, err := candidateOpenTransitionScope(ctx, reader, trust, in.Initial.Identity, b)
	if err != nil {
		return nil, err
	}
	keep := false
	defer func() {
		if !keep {
			s.close()
		}
	}()
	if bytes.Equal(old.continuing.key, s.key) || old.continuing.rootFingerprint == s.rootFingerprint || !sameContinuingPerson(old.continuing, s) {
		return nil, ErrCandidateMembershipTransition
	}
	if err := candidateVerifyRemovedPerson(ctx, reader, old, s, in, b); err != nil {
		return nil, err
	}
	if err := candidateVerifyRemovedLeaf(ctx, reader, old, s, in, b); err != nil {
		return nil, err
	}
	removedTrust := candidateTransitionTrust(old.removed.trust, cut, &in.Removal.Anchor, in.Removed)
	if rejected, err := candidateOpenTransitionScope(ctx, reader, removedTrust, in.RemovedIdentity, b); !errors.Is(err, artifact.ErrAuthority) {
		if rejected != nil {
			rejected.close()
		}
		if err != nil {
			return nil, err
		}
		return nil, ErrCandidateMembershipTransition
	}
	checked, err := candidateVerifyProjection(ctx, reader, s, old.core, cut, &in.Removal, b)
	if err != nil {
		return nil, err
	}
	if err := candidateRejectOtherKey(checked.snapshot.pack, old.removed, b); err != nil {
		return nil, err
	}
	material, err := candidateTransitionMaterial(ctx, reader, candidateFindVersion(checked.snapshot.candidates, old.version), cut, &in.Removal.Snapshot, remaining)
	if err != nil {
		return nil, err
	}
	if material.Digest != old.oldMaterial.Digest || material.VerifiedBytes != old.oldMaterial.VerifiedBytes {
		return nil, ErrCandidateMaterialDigest
	}
	keep = true
	return &candidateRemovalTransition{scope: s, checked: checked, material: *material}, nil
}
