package nexttrust

import (
	"context"
	"slices"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/internal/nextcandidate"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
	"github.com/enbu-net/enbu/pkg/secretmem"
	"github.com/enbu-net/enbu/pkg/signing"
)

type CandidateBoundedAuthorBudget struct {
	Sequence                                  CandidateBoundedBudget
	MaxMaterialBytes, MaxChunks, MaxPlanBytes int
}

func (b *CandidateBoundedAuthorBudget) creation() CandidateCreationBudget {
	return CandidateCreationBudget{Fixture: b.Sequence.Fixture, MaxMaterialBytes: b.MaxMaterialBytes, MaxChunks: b.MaxChunks, MaxPlanBytes: b.MaxPlanBytes}
}
func (b *CandidateBoundedAuthorBudget) cut() CandidateFirstCutBudget {
	return CandidateFirstCutBudget(b.creation())
}
func (b *CandidateBoundedAuthorBudget) valid() bool {
	return b != nil && b.MaxMaterialBytes >= 0 && b.MaxChunks >= 0 && b.MaxChunks <= 4096 && b.MaxPlanBytes > 0
}
func candidateOpenBoundedAuthor(ctx context.Context, source *CandidateFixtureReader, in *CandidateFixtureSequenceInput, b *CandidateBoundedAuthorBudget) (*candidateBoundedState, candidateObjectReader, error) {
	if source == nil || in == nil {
		return nil, nil, artifact.ErrInvalid
	}
	if !b.valid() || len(in.Epochs) >= b.Sequence.MaxCuts {
		return nil, nil, nextwire.ErrPayloadBudget
	}
	reader, err := source.candidateOperation()
	if err != nil {
		return nil, nil, err
	}
	// Verify the latest retained material, not every lifetime byte, in
	// the same bounded read operation which checks the entire exact
	// supplied retained sequence and current history ownership.
	s, err := candidateOpenBounded(ctx, reader, in, []uint64{uint64(len(in.Epochs))}, b.Sequence)
	if err != nil {
		return nil, nil, err
	}
	return s, reader, nil
}

// PrepareCandidateBoundedUpdate authorizes one exact observed-version
// update under the latest independently verified retained Anchor.
func PrepareCandidateBoundedUpdate(ctx context.Context, source *CandidateFixtureReader, past *CandidateFixtureSequenceInput, signer signing.Signer, req *CandidateUpdateInput, b *CandidateBoundedAuthorBudget) (*CandidateCreationPlan, error) {
	if signer == nil || req == nil || b == nil {
		return nil, artifact.ErrInvalid
	}
	if len(req.Value.Data) > b.MaxMaterialBytes || len(req.Value.Data) > b.MaxPlanBytes {
		return nil, nextwire.ErrPayloadBudget
	}
	return secretmem.Run(func() (*CandidateCreationPlan, error) {
		s, _, err := candidateOpenBoundedAuthor(ctx, source, past, b)
		if err != nil {
			return nil, err
		}
		defer s.scope.close()
		return s.authorUpdate(ctx, signer, req, b)
	})
}
func (s *candidateBoundedState) authorUpdate(ctx context.Context, signer signing.Signer, req *CandidateUpdateInput, b *CandidateBoundedAuthorBudget) (*CandidateCreationPlan, error) {
	t := s.scope.trust
	role := s.scope.roles[t.device]
	if role == nil || !slices.Contains(role.person.Rights, nextwire.WriteRight) || !signer.Public().Equal(role.card.Key) {
		return nil, artifact.ErrAuthority
	}
	if len(s.snapshot.candidates) != 1 || req.Expected != s.snapshot.candidates[0].Version {
		return nil, ErrReference
	}
	return candidateAuthorSingleEdit(ctx, s.scope, role.card, signer, &req.Value, b.creation(), req.Expected.Artifact, nil, []nextwire.VersionID{req.Expected})
}

// PrepareCandidateBoundedCut is an isolated unchanged-key direct-update
// successor author. Its exact prior sequence remains required; this
// does not yet replace the product's durable/latest-only pin path.
func PrepareCandidateBoundedCut(ctx context.Context, source *CandidateFixtureReader, past *CandidateFixtureSequenceInput, update *CandidateFixtureLocator, signer signing.Signer, b *CandidateBoundedAuthorBudget) (*CandidateCutPlan, error) {
	if update == nil || signer == nil {
		return nil, artifact.ErrInvalid
	}
	return secretmem.Run(func() (*CandidateCutPlan, error) {
		s, reader, err := candidateOpenBoundedAuthor(ctx, source, past, b)
		if err != nil {
			return nil, err
		}
		defer s.scope.close()
		return s.authorCut(ctx, reader, update, signer, b)
	})
}
func (s *candidateBoundedState) authorCut(ctx context.Context, reader candidateObjectReader, update *CandidateFixtureLocator, signer signing.Signer, b *CandidateBoundedAuthorBudget) (*CandidateCutPlan, error) {
	t := s.scope.trust
	if t.device != t.grant.body.Authority || !signer.Public().Equal(t.card.Key) {
		return nil, artifact.ErrAuthority
	}
	if len(s.history) >= b.Sequence.MaxCuts {
		return nil, nextwire.ErrPayloadBudget
	}
	r, core, err := s.direct(ctx, reader, update, b.Sequence.Fixture)
	if err != nil {
		return nil, err
	}
	old := t.anchor
	seq := uint64(len(s.anchors))
	initial := s.anchors[0].ref
	keys := old.body.Keys
	keys.Skips = s.expectedSkips(seq)
	cut := &nextwire.Anchor{Workspace: old.body.Workspace, Scope: old.body.Scope, Grant: old.grant.ref, Seq: seq, Previous: &old.ref, Horizon: &initial, Keys: keys}
	chunks, err := candidateAuthorCutChunks(ctx, reader, s.scope, core, update, b.cut())
	if err != nil {
		return nil, err
	}
	snap, cov, err := candidateAuthorProjectionPacks(s.scope, core, cut, b.Sequence.Fixture)
	if err != nil {
		return nil, err
	}
	index, page, err := s.authorHistory(r, cut, b.Sequence)
	if err != nil {
		return nil, err
	}
	snapshot := make([][]byte, 0, 3+len(s.history)+len(chunks))
	snapshot = append(snapshot, snap, index)
	for i := range s.history {
		snapshot = append(snapshot, s.history[i].wire)
	}
	snapshot = append(snapshot, page)
	snapshot = append(snapshot, chunks...)
	return s.sealBoundedCut(ctx, cut, snapshot, cov, signer, b)
}
func (s *candidateBoundedState) sealBoundedCut(ctx context.Context, cut *nextwire.Anchor, snapshot [][]byte, cov []byte, signer signing.Signer, b *CandidateBoundedAuthorBudget) (*CandidateCutPlan, error) {
	fb := b.Sequence.Fixture
	body, _, err := nextwire.EncodeAnchorBody(cut, fb.MaxRecordBytes)
	if err != nil {
		return nil, err
	}
	sig, err := nextwire.SignStatement(nextwire.AnchorStatement, body, s.scope.trust.card, signer, fb.MaxRecordBytes)
	if err != nil {
		return nil, err
	}
	wire, ref, err := nextwire.EncodeTrustEnvelope(nextwire.AnchorStatement, body, []nextwire.Signature{sig}, fb.MaxRecordBytes)
	if err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	bundles := []CandidateFixtureBundle{
		{Role: CandidateFixtureAnchorControl, Owner: ref, Objects: [][]byte{wire}},
		{Role: CandidateFixtureSnapshotRoot, Owner: ref, Objects: snapshot},
		{Role: CandidateFixtureCoverageRoot, Owner: ref, Objects: [][]byte{cov}},
	}
	_, locs, err := BuildCandidateFixtureReader(bundles, CandidateFixtureReaderBudget{MaxRoots: 3, MaxObjects: b.MaxChunks + len(s.history) + 5, MaxBytes: b.MaxPlanBytes})
	if err != nil {
		return nil, err
	}
	return &CandidateCutPlan{Cut: CandidateFixtureCut{Anchor: locs[0], Snapshot: locs[1], Coverage: locs[2]}, Bundles: bundles}, nil
}
func (s *candidateBoundedState) authorHistory(r *replayRecord, cut *nextwire.Anchor, b CandidateBoundedBudget) ([]byte, []byte, error) {
	fb := b.Fixture
	limit := min(fb.Payload.MaxBytes, 64<<10)
	plain, err := artifact.EncodeBounded(&candidateFirstHistoryPage{Under: r.anchor.ref, Term: r.anchor.grant.body.Term, Seq: cut.Seq, Previous: s.previousHistory(), Groups: []candidateFirstHistoryGroup{{Commit: r.ref.Statement, Author: r.author, EditCount: 1, Edits: []candidateFirstHistoryEdit{{Artifact: r.changes.Edits[0].Artifact, Operation: candidateHistorySet}}}}}, limit)
	if err != nil {
		return nil, nil, err
	}
	defer clear(plain)
	key := s.scope.key
	page, id, err := nextcandidate.SealPack(cut.Workspace, cut.Scope, nextwire.HistoryPage, key, plain, limit, fb.MaxPackBytes)
	if err != nil {
		return nil, nil, err
	}
	if len(page) > b.MaxHistoryBytes-s.historyBytes {
		return nil, nil, nextwire.ErrPayloadBudget
	}
	idxPlain, err := artifact.EncodeBounded(&candidateFirstHistoryIndex{Pages: append(s.historyIDs(), id)}, fb.Payload.MaxBytes)
	if err != nil {
		return nil, nil, err
	}
	defer clear(idxPlain)
	index, indexID, err := nextcandidate.SealPack(cut.Workspace, cut.Scope, nextwire.HistoryIndex, key, idxPlain, fb.Payload.MaxBytes, fb.MaxPackBytes)
	if err != nil {
		return nil, nil, err
	}
	cut.History = indexID
	return index, page, nil
}
