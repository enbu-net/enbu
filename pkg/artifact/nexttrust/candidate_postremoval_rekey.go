package nexttrust

import (
	"context"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/internal/nextcandidate"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
	"github.com/enbu-net/enbu/pkg/secretmem"
	"github.com/enbu-net/enbu/pkg/signing"
)

// PrepareCandidateRemovalRekey prepares the narrow following Cut: one
// actual new inline Commit and one old known live blob re-encrypted with
// fresh DEK/chunks. It preserves old history and all semantic versions.
// This is not a general rekey scheduler or durable publication.
func PrepareCandidateRemovalRekey(ctx context.Context, source *CandidateFixtureReader, in *CandidateRemovalRekeyInput, signer signing.Signer, b CandidateFirstCutBudget) (*CandidateCutPlan, error) {
	if source == nil || in == nil || signer == nil {
		return nil, artifact.ErrInvalid
	}
	if b.MaxChunks < 0 || b.MaxChunks > 4096 || b.MaxMaterialBytes < 0 || b.MaxPlanBytes <= 0 {
		return nil, nextwire.ErrPayloadBudget
	}
	return secretmem.Run(func() (*CandidateCutPlan, error) {
		reader, err := source.candidateOperation()
		if err != nil {
			return nil, err
		}
		base, err := candidateOpenPostRemoval(ctx, reader, &in.Context, b.Fixture)
		if err != nil {
			return nil, err
		}
		defer base.close()
		if err = candidatePostRemovalSigner(base, signer); err != nil {
			return nil, err
		}
		return candidateAuthorPostRemovalCut(ctx, reader, base, in, signer, b)
	})
}
func candidateAuthorPostRemovalCut(ctx context.Context, reader candidateObjectReader, base *candidatePostRemovalBase, in *CandidateRemovalRekeyInput, signer signing.Signer, b CandidateFirstCutBudget) (*CandidateCutPlan, error) {
	core, record, version, err := candidatePostRemovalReplay(ctx, reader, base, in, b.Fixture)
	if err != nil {
		return nil, err
	}
	s := base.checked.scope
	old := s.trust.anchor
	if old.body.Seq != 3 || old.body.Horizon == nil {
		return nil, ErrHandoverUnsupported
	}
	keys := old.body.Keys
	keys.Skips = []nextwire.RecordRef{old.ref, base.previous.scope.trust.anchor.ref, base.previous.genesis.ref}
	// Retain the previous verified horizon: no retirement during rekey.
	cut := &nextwire.Anchor{Workspace: old.body.Workspace, Scope: old.body.Scope, Grant: old.grant.ref, Seq: 4, Previous: &old.ref, Horizon: old.body.Horizon, Keys: keys}
	prior := candidateFindVersion(core.live, version)
	if prior == nil || prior.Value == nil {
		return nil, ErrCandidateMembershipTransition
	}
	src := &candidateMaterialSource{value: prior.Value, anchor: old, locator: &in.Context.Removal.Snapshot}
	rekey, chunks, err := candidateAuthorRekeyMaterial(ctx, reader, src, b)
	if err != nil {
		return nil, err
	}
	defer clear(rekey.DEK)
	projection, err := candidateReplaceMaterial(core, version, rekey)
	if err != nil {
		return nil, err
	}
	snap, cov, err := candidateAuthorProjectionPacks(s, projection, cut, b.Fixture)
	if err != nil {
		return nil, err
	}
	index, page, err := candidateAuthorPostRemovalHistory(base, record, cut, b.Fixture)
	if err != nil {
		return nil, err
	}
	control, err := candidateCopyPostRemovalControl(ctx, reader, s, b.Fixture)
	if err != nil {
		return nil, err
	}
	snapshot := append([][]byte{snap, index, base.checked.history[1], page}, chunks...)
	return candidateSealPostRemovalCut(ctx, s, cut, control, snapshot, cov, signer, b)
}
func candidateAuthorPostRemovalHistory(base *candidatePostRemovalBase, r *replayRecord, cut *nextwire.Anchor, b CandidateFixtureBudget) ([]byte, []byte, error) {
	s := base.checked.scope
	limit := min(b.Payload.MaxBytes, 64<<10)
	// A previous-audience page is retained by the index, but this new
	// audience does not claim its prior-page chain.
	plain, err := artifact.EncodeBounded(&candidateFirstHistoryPage{Under: r.anchor.ref, Term: r.anchor.grant.body.Term, Seq: cut.Seq, Groups: []candidateFirstHistoryGroup{{Commit: r.ref.Statement, Author: r.author, EditCount: 1, Edits: []candidateFirstHistoryEdit{{Artifact: r.changes.Edits[0].Artifact, Operation: candidateHistorySet}}}}}, limit)
	if err != nil {
		return nil, nil, err
	}
	defer clear(plain)
	page, id, err := nextcandidate.SealPack(cut.Workspace, cut.Scope, nextwire.HistoryPage, s.key, plain, limit, b.MaxPackBytes)
	if err != nil {
		return nil, nil, err
	}
	idx, err := artifact.EncodeBounded(&candidateFirstHistoryIndex{Pages: []nextwire.ObjectID{base.checked.historyID, id}}, b.Payload.MaxBytes)
	if err != nil {
		return nil, nil, err
	}
	defer clear(idx)
	wire, ref, err := nextcandidate.SealPack(cut.Workspace, cut.Scope, nextwire.HistoryIndex, s.key, idx, b.Payload.MaxBytes, b.MaxPackBytes)
	if err != nil {
		return nil, nil, err
	}
	cut.History = ref
	return wire, page, nil
}
func candidateCopyPostRemovalControl(ctx context.Context, reader candidateObjectReader, s *candidateAuthenticatedScope, b CandidateFixtureBudget) ([][]byte, error) {
	t := s.trust
	a := t.anchor
	if len(s.root.Seals) != 1 || len(s.roster) != 1 {
		return nil, ErrHandoverUnsupported
	}
	ids := make([]nextwire.ObjectID, 0, 6)
	ids = append(ids, a.body.Keys.Roster, s.roster[0].Page, a.body.Keys.Tree, a.body.Keys.Paths, s.root.Seals[0].Child)
	seatIndex, err := reader.Get(ctx, &t.anchorRoot, a.body.Keys.Seats, b.MaxPackBytes)
	if err != nil {
		return nil, err
	}
	p, err := checkExactPack(a, a.body.Keys.Seats, nextwire.SeatIndex, seatIndex, b.MaxPackBytes)
	if err != nil {
		return nil, err
	}
	refs, err := nextwire.DecodeSeatIndex(p.Payload, b.Payload.MaxBytes)
	if err != nil {
		return nil, err
	}
	if len(refs) != 1 {
		return nil, ErrHandoverUnsupported
	}
	ids = append(ids, refs[0].Page)
	out := [][]byte{seatIndex}
	for _, id := range ids {
		wire, err := reader.Get(ctx, &t.anchorRoot, id, b.MaxPackBytes)
		if err != nil {
			return nil, err
		}
		out = append(out, wire)
	}
	return out, nil
}
func candidateSealPostRemovalCut(ctx context.Context, s *candidateAuthenticatedScope, cut *nextwire.Anchor, control, snapshot [][]byte, cov []byte, signer signing.Signer, b CandidateFirstCutBudget) (*CandidateCutPlan, error) {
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
	_, locs, err := BuildCandidateFixtureReader(bundles, CandidateFixtureReaderBudget{MaxRoots: 3, MaxObjects: b.MaxChunks + 16, MaxBytes: b.MaxPlanBytes})
	if err != nil {
		return nil, err
	}
	return &CandidateCutPlan{Cut: CandidateFixtureCut{Anchor: locs[0], Snapshot: locs[1], Coverage: locs[2]}, Bundles: bundles}, nil
}
