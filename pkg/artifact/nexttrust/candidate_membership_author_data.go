package nexttrust

import (
	"context"
	"crypto/sha256"
	"math"

	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
	"github.com/enbu-net/enbu/pkg/signing"
)

func candidateAuthorMembershipData(ctx context.Context, reader candidateObjectReader, old *candidateMembershipContext, change *CandidateMembershipChange, cut *nextwire.Anchor, key []byte, b CandidateFirstCutBudget) ([][]byte, []byte, bool, error) {
	return candidateAuthorMembershipDataMode(ctx, reader, old, change, cut, key, b, false)
}
func candidateAuthorMembershipDataMode(ctx context.Context, reader candidateObjectReader, old *candidateMembershipContext, change *CandidateMembershipChange, cut *nextwire.Anchor, key []byte, b CandidateFirstCutBudget, multiDirect bool) ([][]byte, []byte, bool, error) {
	s := old.scope
	records, err := candidateCommitRecords(ctx, reader, s, change.Commits, b.Fixture)
	if err != nil {
		return nil, nil, false, err
	}
	return candidateAuthorMembershipRecords(ctx, reader, old, change, records, cut, key, b, multiDirect)
}
func candidateAuthorMembershipRecords(ctx context.Context, reader candidateObjectReader, old *candidateMembershipContext, change *CandidateMembershipChange, records []*replayRecord, cut *nextwire.Anchor, key []byte, b CandidateFirstCutBudget, multiDirect bool) ([][]byte, []byte, bool, error) {
	s := old.scope
	core, err := replayEpochCore(s.trust.anchor, old.snapshot.candidates, records, b.Fixture.Replay)
	if err != nil {
		return nil, nil, false, err
	}
	if len(core.applied) != len(records) {
		return nil, nil, false, ErrCandidateCoverageMismatch
	}
	chunks, err := candidateAuthorMembershipMaterial(ctx, reader, old, core, records, change, b)
	if err != nil {
		return nil, nil, false, err
	}
	snapshot, cov, err := candidateAuthorProjectionWithKey(core, cut, key, b.Fixture)
	if err != nil {
		return nil, nil, false, err
	}
	history, err := candidateAuthorMembershipHistoryMode(ctx, reader, old, records, cut, key, b.Fixture, multiDirect)
	if err != nil {
		return nil, nil, false, err
	}
	out := make([][]byte, 0, 1+len(history)+len(chunks))
	out = append(out, snapshot)
	out = append(out, history...)
	hasBlob := false
	for i := range core.live {
		if v := core.live[i].Value; v != nil && v.Material.Blob != nil {
			hasBlob = true
			break
		}
	}
	return append(out, chunks...), cov, hasBlob, nil
}

// Copy each exact live value from its actual introducing current
// Snapshot or newly accepted Commit. Aggregate logical read limits
// apply even when repeated ciphertext can be stored once per root.
func candidateAuthorMembershipMaterial(ctx context.Context, reader candidateObjectReader, old *candidateMembershipContext, core *replayCoreResult, records []*replayRecord, change *CandidateMembershipChange, b CandidateFirstCutBudget) ([][]byte, error) {
	var out [][]byte
	seen := make(map[nextwire.ObjectID]bool)
	remaining := b.MaxPlanBytes
	origins, err := candidateMembershipCommitRoots(records, change.Commits)
	if err != nil {
		return nil, err
	}
	for i := range core.live {
		v := &core.live[i]
		if v.Previous != nil {
			return nil, ErrHandoverUnsupported
		}
		if v.Value == nil {
			continue
		}
		loc := &old.snapshotRoot
		if origin, ok := origins[v.Version.Commit]; ok {
			loc = &origin
		}
		chunks, err := candidateAuthorValueChunks(ctx, reader, old.scope.trust.anchor, v.Value, loc, b)
		if err != nil {
			return nil, err
		}
		if blob := v.Value.Material.Blob; blob != nil {
			// candidateAuthorValueChunks has already bounded Size by
			// nonnegative MaxMaterialBytes and Chunks by MaxChunks.
			if blob.Size > uint64(math.MaxInt) {
				return nil, nextwire.ErrPayloadBudget
			}
			b.MaxMaterialBytes -= int(blob.Size)
			b.MaxChunks -= len(blob.Chunks)
		} else {
			b.MaxMaterialBytes -= len(v.Value.Material.Inline)
		}
		for _, raw := range chunks {
			id := nextwire.ObjectID(sha256.Sum256(raw))
			if seen[id] {
				continue
			}
			if len(raw) > remaining {
				return nil, nextwire.ErrPayloadBudget
			}
			remaining -= len(raw)
			seen[id] = true
			out = append(out, raw)
		}
	}
	return out, nil
}
func candidateSealGenericMembership(ctx context.Context, s *candidateAuthenticatedScope, cut *nextwire.Anchor, control, snapshot [][]byte, cov []byte, signer signing.Signer, b CandidateFirstCutBudget) (*CandidateCutPlan, error) {
	body, _, err := nextwire.EncodeAnchorBody(cut, b.Fixture.MaxRecordBytes)
	if err != nil {
		return nil, err
	}
	sig, err := nextwire.SignStatement(nextwire.AnchorStatement, body, s.trust.card, signer, b.Fixture.MaxRecordBytes)
	if err != nil {
		return nil, err
	}
	wire, ref, err := nextwire.EncodeTrustEnvelope(nextwire.AnchorStatement, body, []nextwire.Signature{sig}, b.Fixture.MaxRecordBytes)
	if err != nil {
		return nil, err
	}
	if err = ctx.Err(); err != nil {
		return nil, err
	}
	bundles := []CandidateFixtureBundle{{Role: CandidateFixtureAnchorControl, Owner: ref, Objects: append([][]byte{wire}, control...)}, {Role: CandidateFixtureSnapshotRoot, Owner: ref, Objects: snapshot}, {Role: CandidateFixtureCoverageRoot, Owner: ref, Objects: [][]byte{cov}}}
	_, locs, err := BuildCandidateFixtureReader(bundles, CandidateFixtureReaderBudget{MaxRoots: 3, MaxObjects: b.MaxChunks + CandidateBoundedHistoryLimit + 32, MaxBytes: b.MaxPlanBytes})
	if err != nil {
		return nil, err
	}
	return &CandidateCutPlan{Cut: CandidateFixtureCut{Anchor: locs[0], Snapshot: locs[1], Coverage: locs[2]}, Bundles: bundles}, nil
}

// Each introducing root is independently authenticated by candidateCommitRecords.
// Require exact ref/index correspondence and unique statement, not an implicit
// first-root fallback. Snapshot versions are handled by their existing own root.
func candidateMembershipCommitRoots(records []*replayRecord, locs []CandidateFixtureLocator) (map[nextwire.StatementID]CandidateFixtureLocator, error) {
	if len(records) != len(locs) {
		return nil, ErrReference
	}
	if len(records) == 0 {
		return map[nextwire.StatementID]CandidateFixtureLocator{}, nil
	}
	out := make(map[nextwire.StatementID]CandidateFixtureLocator, len(records))
	for i, r := range records {
		loc := locs[i]
		if !r.valid() || !candidateScaleReceiptLocator(&loc, r.ref, CandidateFixtureCommitRoot) {
			return nil, ErrReference
		}
		if _, duplicate := out[r.ref.Statement]; duplicate {
			return nil, ErrCandidateCoverageMismatch
		}
		out[r.ref.Statement] = loc
	}
	return out, nil
}
