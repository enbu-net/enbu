package nexttrust

import (
	"context"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/internal/nextcandidate"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
	"github.com/enbu-net/enbu/pkg/secretmem"
	"github.com/enbu-net/enbu/pkg/signing"
)

// PrepareCandidateSecondCut seals one independently verified direct
// update as a same-term second Cut, retaining the explicit genesis
// horizon and both chronological history pages. No pruning, retirement,
// persistence or publication is performed.
func PrepareCandidateSecondCut(ctx context.Context, source *CandidateFixtureReader, in *CandidateSecondCutInput, signer signing.Signer, b CandidateFirstCutBudget) (*CandidateSecondCutPlan, error) {
	if source == nil || in == nil || signer == nil {
		return nil, artifact.ErrInvalid
	}
	if b.MaxChunks < 0 || b.MaxChunks > 4096 || b.MaxMaterialBytes < 0 || b.MaxPlanBytes <= 0 {
		return nil, nextwire.ErrPayloadBudget
	}
	return secretmem.Run(func() (*CandidateSecondCutPlan, error) {
		reader, err := source.candidateOperation()
		if err != nil {
			return nil, err
		}
		base, err := candidateOpenSecondBase(ctx, reader, in, b.Fixture)
		if err != nil {
			return nil, err
		}
		defer base.context.scope.close()
		t := base.context.scope.trust
		if t.device != t.grant.body.Authority || !signer.Public().Equal(t.card.Key) {
			return nil, artifact.ErrAuthority
		}
		return candidateAuthorSecondCut(ctx, reader, base, &in.Update, signer, b)
	})
}
func candidateAuthorSecondCut(ctx context.Context, reader candidateObjectReader, base *candidateSecondBase, update *CandidateFixtureLocator, signer signing.Signer, b CandidateFirstCutBudget) (*CandidateSecondCutPlan, error) {
	s := base.context.scope
	old := s.trust.anchor
	initial := base.context.initial.ref
	keys := old.body.Keys
	keys.Skips = []nextwire.RecordRef{old.ref, initial}
	cut := &nextwire.Anchor{Workspace: old.body.Workspace, Scope: old.body.Scope, Grant: old.grant.ref, Seq: 2, Previous: &old.ref, Horizon: &initial, Keys: keys}
	chunks, err := candidateAuthorCutChunks(ctx, reader, s, base.core, update, b)
	if err != nil {
		return nil, err
	}
	snap, cov, err := candidateAuthorProjectionPacks(s, base.core, cut, b.Fixture)
	if err != nil {
		return nil, err
	}
	index, page, err := candidateAuthorSecondHistory(base, cut, b.Fixture)
	if err != nil {
		return nil, err
	}
	snapshot := append([][]byte{snap, index, base.context.firstHistoryWire, page}, chunks...)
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
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	bundles := []CandidateFixtureBundle{
		{Role: CandidateFixtureAnchorControl, Owner: ref, Objects: [][]byte{wire}},
		{Role: CandidateFixtureSnapshotRoot, Owner: ref, Objects: snapshot},
		{Role: CandidateFixtureCoverageRoot, Owner: ref, Objects: [][]byte{cov}},
	}
	_, locs, err := BuildCandidateFixtureReader(bundles, CandidateFixtureReaderBudget{MaxRoots: 3, MaxObjects: b.MaxChunks + 6, MaxBytes: b.MaxPlanBytes})
	if err != nil {
		return nil, err
	}
	return &CandidateSecondCutPlan{Cut: CandidateFixtureCut{Anchor: locs[0], Snapshot: locs[1], Coverage: locs[2]}, Bundles: bundles}, nil
}
func candidateAuthorSecondHistory(base *candidateSecondBase, cut *nextwire.Anchor, b CandidateFixtureBudget) ([]byte, []byte, error) {
	r := base.record
	key := base.context.scope.key
	prev := base.context.firstHistory
	limit := min(b.Payload.MaxBytes, 64<<10)
	pagePlain, err := artifact.EncodeBounded(&candidateFirstHistoryPage{Under: r.anchor.ref, Term: r.anchor.grant.body.Term, Seq: cut.Seq, Previous: &prev, Groups: []candidateFirstHistoryGroup{{Commit: r.ref.Statement, Author: r.author, EditCount: 1, Edits: []candidateFirstHistoryEdit{{Artifact: r.changes.Edits[0].Artifact, Operation: candidateHistorySet}}}}}, limit)
	if err != nil {
		return nil, nil, err
	}
	defer clear(pagePlain)
	page, pageID, err := nextcandidate.SealPack(cut.Workspace, cut.Scope, nextwire.HistoryPage, key, pagePlain, limit, b.MaxPackBytes)
	if err != nil {
		return nil, nil, err
	}
	indexPlain, err := artifact.EncodeBounded(&candidateFirstHistoryIndex{Pages: []nextwire.ObjectID{prev, pageID}}, b.Payload.MaxBytes)
	if err != nil {
		return nil, nil, err
	}
	defer clear(indexPlain)
	index, id, err := nextcandidate.SealPack(cut.Workspace, cut.Scope, nextwire.HistoryIndex, key, indexPlain, b.Payload.MaxBytes, b.MaxPackBytes)
	if err != nil {
		return nil, nil, err
	}
	cut.History = id
	return index, page, nil
}
