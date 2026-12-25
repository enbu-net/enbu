package nexttrust

import (
	"bytes"
	"context"
	"crypto/sha512"
	"slices"

	agefile "filippo.io/age"
	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
	"github.com/enbu-net/enbu/pkg/secretmem"
)

type CandidateAuthoredRekeyInput struct {
	Request         CandidateRemovalRekeyInput
	Cut             CandidateFixtureCut
	RemovedIdentity *agefile.HybridIdentity
}
type CandidateAuthoredRekeyObservation struct {
	Removal                        CandidateAuthoredRemovalObservation
	Reencrypted                    CandidateFixtureMaterialObservation
	NewVersion                     nextwire.VersionID
	NewDigest                      artifact.Digest
	NewChangesDenied, OldDEKDenied bool
	History                        CandidateVerifiedHistoryEntry
}

func CheckCandidateAuthoredRekey(ctx context.Context, source candidateFixtureSource, in *CandidateAuthoredRekeyInput, b CandidateFixtureBudget) (*CandidateAuthoredRekeyObservation, error) {
	if source == nil || in == nil || in.RemovedIdentity == nil {
		return nil, artifact.ErrInvalid
	}
	return secretmem.Run(func() (*CandidateAuthoredRekeyObservation, error) {
		reader, err := source.candidateOperation()
		if err != nil {
			return nil, err
		}
		base, err := candidateOpenPostRemoval(ctx, reader, &in.Request.Context, b)
		if err != nil {
			return nil, err
		}
		defer base.close()
		return candidateVerifyPostRemoval(ctx, reader, base, in, b)
	})
}
func candidateVerifyPostRemoval(ctx context.Context, reader candidateObjectReader, base *candidatePostRemovalBase, in *CandidateAuthoredRekeyInput, b CandidateFixtureBudget) (*CandidateAuthoredRekeyObservation, error) {
	s := base.checked.scope
	old := base.previous.scope
	req := &in.Request.Context
	immediate, err := candidateCheckRemovedIdentity(ctx, reader, base.previous, base.checked, &CandidateAuthoredRemovalInput{Request: req.Request, Cut: req.Removal, RemovedIdentity: in.RemovedIdentity}, b)
	if err != nil {
		return nil, err
	}
	core, record, version, err := candidatePostRemovalReplay(ctx, reader, base, &in.Request, b)
	if err != nil {
		return nil, err
	}
	if err = candidateOldKeyRejectsNewChanges(ctx, reader, s, old, &in.Request.NewCommit, b); err != nil {
		return nil, err
	}
	cut, err := candidateReadSuccessor(ctx, reader, s, &in.Cut.Anchor, b)
	if err != nil {
		return nil, err
	}
	prev := s.trust.anchor
	if cut.body.Seq != 4 || cut.body.Horizon == nil || prev.body.Horizon == nil || *cut.body.Horizon != *prev.body.Horizon ||
		!slices.Equal(cut.body.Keys.Skips, []nextwire.RecordRef{prev.ref, old.trust.anchor.ref, base.previous.genesis.ref}) {
		return nil, ErrLink
	}
	snap, material, err := candidateVerifyPostRemovalProjection(ctx, reader, base, in, core, version, cut, b)
	if err != nil {
		return nil, err
	}
	if material.Digest != immediate.OldMaterial.Digest || material.VerifiedBytes != immediate.OldMaterial.VerifiedBytes {
		return nil, ErrCandidateMaterialDigest
	}
	history, err := candidateVerifyPostRemovalHistory(ctx, reader, base, record, cut, &in.Cut.Snapshot, b)
	if err != nil {
		return nil, err
	}
	newID := nextwire.VersionID{Artifact: record.changes.Edits[0].Artifact, Commit: record.ref.Statement}
	newV := candidateFindVersion(snap.candidates, newID)
	if newV == nil || newV.Value == nil || newV.Value.Material.Blob != nil {
		return nil, ErrCandidateMembershipTransition
	}
	return &CandidateAuthoredRekeyObservation{Removal: *immediate, Reencrypted: *material, NewVersion: newID, NewDigest: artifact.Digest(sha512.Sum384(newV.Value.Material.Inline)), NewChangesDenied: true, OldDEKDenied: true, History: *history}, nil
}
func candidateVerifyPostRemovalProjection(ctx context.Context, reader candidateObjectReader, base *candidatePostRemovalBase, in *CandidateAuthoredRekeyInput, core *replayCoreResult, version nextwire.VersionID, cut *AnchorProof, b CandidateFixtureBudget) (*candidateAuthenticatedSnapshot, *CandidateFixtureMaterialObservation, error) {
	s := base.checked.scope
	old := base.previous.scope
	req := &in.Request.Context

	freshTrust := candidateTransitionTrust(s.trust, cut, &in.Cut.Anchor, s.trust.device)
	fresh, err := candidateOpenTransitionScope(ctx, reader, freshTrust, req.Request.Promotion.Admission.First.Initial.Identity, b)
	if err != nil {
		return nil, nil, err
	}
	defer fresh.close()
	if !sameContinuingPerson(s, fresh) || !bytes.Equal(s.key, fresh.key) || s.rootFingerprint != fresh.rootFingerprint {
		return nil, nil, ErrCandidateMembershipTransition
	}
	snap, err := candidateSnapshot(ctx, reader, fresh, cut, &in.Cut.Snapshot, b)
	if err != nil {
		return nil, nil, err
	}
	v := candidateFindVersion(snap.candidates, version)
	if v == nil || v.Value == nil {
		return nil, nil, ErrCandidateMembershipTransition
	}
	expected, err := candidateReplaceMaterial(core, version, v.Value.Material.Blob)
	if err != nil {
		return nil, nil, err
	}
	checked, err := candidateVerifyProjection(ctx, reader, fresh, expected, cut, &in.Cut, b)
	if err != nil {
		return nil, nil, err
	}
	if err = candidateRejectOtherKey(checked.snapshot.pack, old, b); err != nil {
		return nil, nil, err
	}
	original := candidateFindVersion(core.live, version)
	if original == nil || original.Value == nil {
		return nil, nil, ErrCandidateMembershipTransition
	}
	material, err := candidateVerifyRekeyChunks(ctx, reader, original, v, cut, &in.Cut.Snapshot, b.Material)
	if err != nil {
		return nil, nil, err
	}
	return snap, material, nil
}

func candidateVerifyRekeyChunks(ctx context.Context, reader candidateObjectReader, old, newV *nextwire.SnapshotCandidate, cut *AnchorProof, loc *CandidateFixtureLocator, b CandidateFixtureMaterialBudget) (*CandidateFixtureMaterialObservation, error) {
	a, z := old.Value.Material.Blob, newV.Value.Material.Blob
	if !candidateRekeyRepresentation(a, z) {
		return nil, ErrCandidateMembershipTransition
	}
	material, err := candidateTransitionMaterial(ctx, reader, newV, cut, loc, &b)
	if err != nil {
		return nil, err
	}
	if uint64(len(z.Chunks)) > b.MaxChunks || z.Size > b.MaxFetchedBytes {
		return nil, nextwire.ErrPayloadBudget
	}
	for i, id := range z.Chunks {
		size := nextwire.MaterialChunkBytes
		if i == len(z.Chunks)-1 {
			size = z.Size - uint64(i)*nextwire.MaterialChunkBytes
		}
		p, err := candidateFetchPack(ctx, reader, loc, cut, id, nextwire.Material, min(b.MaxPackBytes, int(size)+512))
		if err != nil {
			return nil, err
		}
		// The same exact ciphertext has already been opened and checked
		// with the new DEK. No fetch/budget error passes as separation.
		if plain, err := candidateOpenPack(p, a.DEK, int(size)); err == nil {
			clear(plain)
			return nil, ErrCandidateMembershipTransition
		}
	}
	return material, nil
}
func candidateVerifyPostRemovalHistory(ctx context.Context, reader candidateObjectReader, base *candidatePostRemovalBase, r *replayRecord, cut *AnchorProof, loc *CandidateFixtureLocator, b CandidateFixtureBudget) (*CandidateVerifiedHistoryEntry, error) {
	s := base.checked.scope
	old := base.previous.scope
	p, err := candidateFetchPack(ctx, reader, loc, cut, cut.body.History, nextwire.HistoryIndex, b.MaxPackBytes)
	if err != nil {
		return nil, err
	}
	if err = candidateRejectOtherKey(p, old, b); err != nil {
		return nil, err
	}
	plain, err := candidateOpenPack(p, s.key, b.Payload.MaxBytes)
	if err != nil {
		return nil, err
	}
	defer clear(plain)
	var idx candidateFirstHistoryIndex
	if err = artifact.DecodeBounded(plain, &idx, b.Payload.MaxBytes); err != nil {
		return nil, err
	}
	if len(idx.Pages) != 2 || idx.Pages[0] != base.checked.historyID || idx.Pages[1] == idx.Pages[0] {
		return nil, ErrCandidateHistoryMismatch
	}
	carried, err := reader.Get(ctx, loc, idx.Pages[0], b.MaxPackBytes)
	if err != nil {
		return nil, err
	}
	if !bytes.Equal(carried, base.checked.history[1]) {
		return nil, ErrCandidateHistoryMismatch
	}
	page, err := candidateFetchPack(ctx, reader, loc, cut, idx.Pages[1], nextwire.HistoryPage, b.MaxPackBytes)
	if err != nil {
		return nil, err
	}
	if err = candidateRejectOtherKey(page, old, b); err != nil {
		return nil, err
	}
	limit := min(b.Payload.MaxBytes, 64<<10)
	pagePlain, err := candidateOpenPack(page, s.key, limit)
	if err != nil {
		return nil, err
	}
	defer clear(pagePlain)
	var decoded candidateFirstHistoryPage
	if err = artifact.DecodeBounded(pagePlain, &decoded, limit); err != nil {
		return nil, err
	}
	return candidateVerifiedBoundedHistory(&decoded, nil, r, cut)
}
