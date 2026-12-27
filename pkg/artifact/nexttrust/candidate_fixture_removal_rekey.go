package nexttrust

import (
	"bytes"
	"context"
	"slices"

	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
)

func candidateTransitionMaterial(ctx context.Context, reader candidateObjectReader, v *nextwire.SnapshotCandidate, a *AnchorProof, loc *CandidateFixtureLocator, b *CandidateFixtureMaterialBudget) (*CandidateFixtureMaterialObservation, error) {
	if v == nil || v.Value == nil || v.Value.Material.Blob == nil {
		return nil, ErrCandidateMaterialUnavailable
	}
	if b == nil || b.MaxRequests < 1 {
		return nil, nextwire.ErrPayloadBudget
	}
	b.MaxRequests--
	src := &candidateMaterialSource{value: v.Value, anchor: a, locator: loc}
	source := CandidateMaterialSuccessorRoot
	if loc.Role == CandidateFixtureCommitRoot {
		source = CandidateMaterialReplayRoot
	}
	req := &CandidateFixtureMaterialRequest{Version: v.Version, Mode: CandidateMaterialFull, Source: source}
	c := candidateMaterialContext{reader: reader, budget: *b}
	got, err := c.readSelected(ctx, req, src)
	*b = c.budget
	return got, err
}
func candidateCompleteRekey(ctx context.Context, reader candidateObjectReader, old *candidateRemovalInitial, transition *candidateRemovalTransition, in *CandidateFixtureRemovalInput, b CandidateFixtureBudget, remaining *CandidateFixtureMaterialBudget) (*AnchorProof, *CandidateFixtureMaterialObservation, error) {
	s := transition.scope
	commits, err := candidateCommitRecords(ctx, reader, s, []CandidateFixtureLocator{in.NewCommit}, b)
	if err != nil {
		return nil, nil, err
	}
	core, err := replayEpochCore(s.trust.anchor, transition.checked.snapshot.candidates, commits, b.Replay)
	if err != nil {
		return nil, nil, err
	}
	if len(core.applied) != 1 || len(core.live) != 2 {
		return nil, nil, ErrCandidateMembershipTransition
	}
	if err := candidateOldKeyRejectsNewChanges(ctx, reader, s, old.removed, &in.NewCommit, b); err != nil {
		return nil, nil, err
	}
	cut, err := candidateReadSuccessor(ctx, reader, s, &in.Rekey.Anchor, b)
	if err != nil {
		return nil, nil, err
	}
	if cut.body.Horizon == nil || *cut.body.Horizon != s.trust.anchor.ref {
		return nil, nil, ErrLink
	}
	if err := checkAdmissionSeriesSkips([]*AnchorProof{old.continuing.trust.anchor, s.trust.anchor}, cut); err != nil {
		return nil, nil, err
	}
	delta, err := candidateCutCoverage(ctx, reader, s, cut, &in.Rekey.Coverage, b)
	if err != nil {
		return nil, nil, err
	}
	if len(delta.Handles) != 0 || !slices.Equal(core.applied, delta.Covered) {
		return nil, nil, ErrCandidateCoverageMismatch
	}
	snap, err := candidateSnapshot(ctx, reader, s, cut, &in.Rekey.Snapshot, b)
	if err != nil {
		return nil, nil, err
	}
	if err := candidateRejectOtherKey(snap.pack, old.removed, b); err != nil {
		return nil, nil, err
	}
	material, err := candidateVerifyRekeyedMaterial(ctx, reader, old, core, snap, cut, &in.Rekey.Snapshot, b, remaining)
	if err != nil {
		return nil, nil, err
	}
	return cut, material, nil
}
func candidateOldKeyRejectsNewChanges(ctx context.Context, reader candidateObjectReader, newScope, removed *candidateAuthenticatedScope, loc *CandidateFixtureLocator, b CandidateFixtureBudget) error {
	// Caller already verified this exact signed Commit and new-key
	// Changes. Re-fetch those exact ciphertext bytes, then try only the
	// previously authenticated old scope key, not a malformed proof.
	wire, err := candidateRecord(ctx, reader, loc, CandidateFixtureCommitRoot, b.MaxRecordBytes)
	if err != nil {
		return err
	}
	commit, err := nextwire.DecodeCommit(wire, b.MaxRecordBytes)
	if err != nil {
		return err
	}
	if commit.Ref != loc.Owner || commit.Commit.Anchor != newScope.trust.anchor.ref {
		return ErrReference
	}
	pack, err := candidateFetchPack(ctx, reader, loc, newScope.trust.anchor, commit.Commit.Changes, nextwire.Changes, b.MaxPackBytes)
	if err != nil {
		return err
	}
	return candidateRejectOtherKey(pack, removed, b)
}
func candidateVerifyRekeyedMaterial(ctx context.Context, reader candidateObjectReader, old *candidateRemovalInitial, core *replayCoreResult, snap *candidateAuthenticatedSnapshot, cut *AnchorProof, loc *CandidateFixtureLocator, b CandidateFixtureBudget, remaining *CandidateFixtureMaterialBudget) (*CandidateFixtureMaterialObservation, error) {
	expected := slices.Clone(core.live)
	before := candidateFindVersion(expected, old.version)
	after := candidateFindVersion(snap.candidates, old.version)
	if before == nil || after == nil || before.Value == nil || after.Value == nil {
		return nil, ErrCandidateMembershipTransition
	}
	a, z := before.Value.Material.Blob, after.Value.Material.Blob
	if !candidateRekeyBlob(a, z) {
		return nil, ErrCandidateMembershipTransition
	}
	// Only the material representation of this exact known version may
	// change. Everything else, including new Commit data, metadata,
	// author, version and conflict state, compares canonically.
	copyValue := *before.Value
	copyValue.Material.Blob = z
	before.Value = &copyValue
	w0, err := nextwire.EncodeSnapshot(expected, b.Payload)
	if err != nil {
		return nil, err
	}
	defer clear(w0)
	w1, err := nextwire.EncodeSnapshot(snap.candidates, b.Payload)
	if err != nil {
		return nil, err
	}
	defer clear(w1)
	if !bytes.Equal(w0, w1) {
		return nil, ErrSnapshotAuditMismatch
	}
	material, err := candidateTransitionMaterial(ctx, reader, after, cut, loc, remaining)
	if err != nil {
		return nil, err
	}
	if material.Digest != old.oldMaterial.Digest || material.VerifiedBytes != old.oldMaterial.VerifiedBytes {
		return nil, ErrCandidateMaterialDigest
	}
	// This single-chunk fixture previously authenticated the old DEK
	// via the removed reader and the new exact ciphertext via the
	// continuing reader. Neither a missing root nor a read error
	// suffices as evidence of cryptographic separation.
	if remaining.MaxChunks == 0 || z.Size > remaining.MaxFetchedBytes || z.Size > nextwire.MaterialChunkBytes {
		return nil, nextwire.ErrPayloadBudget
	}
	remaining.MaxChunks--
	remaining.MaxFetchedBytes -= z.Size
	pack, err := candidateFetchPack(ctx, reader, loc, cut, z.Chunks[0], nextwire.Material, b.Material.MaxPackBytes)
	if err != nil {
		return nil, err
	}
	if plain, err := candidateOpenPack(pack, a.DEK, int(z.Size)); err == nil {
		clear(plain)
		return nil, ErrCandidateMembershipTransition
	}
	return material, nil
}
func candidateRekeyBlob(a, z *nextwire.BlobMaterial) bool {
	return a != nil && z != nil && a.Size == z.Size && a.SHA256 == z.SHA256 && a.Size > 0 && a.Size <= nextwire.MaterialChunkBytes && len(a.Chunks) == 1 && len(z.Chunks) == 1 && !bytes.Equal(a.DEK, z.DEK) && a.Chunks[0] != z.Chunks[0]
}
