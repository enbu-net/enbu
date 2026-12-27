package nexttrust

import (
	"context"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/internal/nextcandidate"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
	"github.com/enbu-net/enbu/pkg/signing"
)

func candidateAuthorFirstCut(ctx context.Context, reader candidateObjectReader, base *candidateFirstCutBase, commitRoot *CandidateFixtureLocator, signer signing.Signer, b CandidateFirstCutBudget) (*CandidateFirstCutPlan, error) {
	old := base.scope.trust.anchor
	keys := old.body.Keys
	keys.Skips = []nextwire.RecordRef{old.ref}
	cut := &nextwire.Anchor{Workspace: old.body.Workspace, Scope: old.body.Scope, Grant: old.grant.ref, Seq: 1, Previous: &old.ref, Horizon: &old.ref, Keys: keys}
	chunks, err := candidateAuthorCutChunks(ctx, reader, base.scope, base.core, commitRoot, b)
	if err != nil {
		return nil, err
	}
	snapshot, coverage, err := candidateAuthorCutPacks(base, cut, b.Fixture)
	if err != nil {
		return nil, err
	}
	snapshot = append(snapshot, chunks...)
	body, _, err := nextwire.EncodeAnchorBody(cut, b.Fixture.MaxRecordBytes)
	if err != nil {
		return nil, err
	}
	sig, err := nextwire.SignStatement(nextwire.AnchorStatement, body, base.scope.trust.card, signer, b.Fixture.MaxRecordBytes)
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
	// Permanent Anchor owns just the newly introduced signed record.
	// Unchanged tree/card/roster objects remain in the prior permanent
	// root; this narrow existing-pin cut uses the verified old context.
	bundles := []CandidateFixtureBundle{
		{Role: CandidateFixtureAnchorControl, Owner: ref, Objects: [][]byte{wire}},
		{Role: CandidateFixtureSnapshotRoot, Owner: ref, Objects: snapshot},
		{Role: CandidateFixtureCoverageRoot, Owner: ref, Objects: [][]byte{coverage}},
	}
	_, locs, err := BuildCandidateFixtureReader(bundles, CandidateFixtureReaderBudget{MaxRoots: 3, MaxObjects: b.MaxChunks + 5, MaxBytes: b.MaxPlanBytes})
	if err != nil {
		return nil, err
	}
	return &CandidateFirstCutPlan{Cut: CandidateFixtureCut{Anchor: locs[0], Snapshot: locs[1], Coverage: locs[2]}, Bundles: bundles}, nil
}
func candidateAuthorCutPacks(base *candidateFirstCutBase, cut *nextwire.Anchor, b CandidateFixtureBudget) ([][]byte, []byte, error) {
	snap, cov, err := candidateAuthorProjectionPacks(base.scope, base.core, cut, b)
	if err != nil {
		return nil, nil, err
	}
	history, page, historyID, err := candidateAuthorFirstHistory(base, cut, b)
	if err != nil {
		return nil, nil, err
	}
	cut.History = historyID
	return [][]byte{snap, history, page}, cov, nil
}
func candidateAuthorProjectionPacks(scope *candidateAuthenticatedScope, core *replayCoreResult, cut *nextwire.Anchor, b CandidateFixtureBudget) ([]byte, []byte, error) {
	return candidateAuthorProjectionWithKey(core, cut, scope.key, b)
}
func candidateAuthorProjectionWithKey(core *replayCoreResult, cut *nextwire.Anchor, key []byte, b CandidateFixtureBudget) ([]byte, []byte, error) {
	plain, err := nextwire.EncodeSnapshot(core.live, b.Payload)
	if err != nil {
		return nil, nil, err
	}
	defer clear(plain)
	snap, id, err := nextcandidate.SealPack(cut.Workspace, cut.Scope, nextwire.Snapshot, key, plain, b.Payload.MaxBytes, b.MaxPackBytes)
	if err != nil {
		return nil, nil, err
	}
	cut.Snapshot = id
	cut.SnapshotDigest, err = nextwire.SuppliedSnapshotDigest(core.live, cut.Scope, key, b.Payload)
	if err != nil {
		return nil, nil, err
	}
	covPlain, err := nextwire.EncodeCoverageDelta(&nextwire.CoverageDelta{Covered: core.applied, Handles: []nextwire.StatementID{}}, b.Payload)
	if err != nil {
		return nil, nil, err
	}
	cov, covID, err := nextcandidate.SealPack(cut.Workspace, cut.Scope, nextwire.Coverage, key, covPlain, b.Payload.MaxBytes, b.MaxPackBytes)
	if err != nil {
		return nil, nil, err
	}
	cut.Coverage = covID
	return snap, cov, nil
}
func candidateAuthorFirstHistory(base *candidateFirstCutBase, cut *nextwire.Anchor, b CandidateFixtureBudget) ([]byte, []byte, nextwire.ObjectID, error) {
	r := base.record
	// One direct edit, one complete history group, no omission/time.
	// History uses the accepted predecessor's scope key, which this
	// unchanged-generation cut retains. The index exposes only page ID.
	pagePlain, err := artifact.EncodeBounded([]any{r.anchor.ref, r.anchor.grant.body.Term, cut.Seq, nil, nil, uint64(0), []any{[]any{r.ref.Statement, r.author, nil, uint64(1), []any{[]any{r.changes.Edits[0].Artifact, candidateHistorySet}}}}}, min(b.Payload.MaxBytes, 64<<10))
	if err != nil {
		return nil, nil, nextwire.ObjectID{}, err
	}
	defer clear(pagePlain)
	page, pageID, err := nextcandidate.SealPack(cut.Workspace, cut.Scope, nextwire.HistoryPage, base.scope.key, pagePlain, min(b.Payload.MaxBytes, 64<<10), b.MaxPackBytes)
	if err != nil {
		return nil, nil, nextwire.ObjectID{}, err
	}
	indexPlain, err := artifact.EncodeBounded([]any{[]nextwire.ObjectID{pageID}}, b.Payload.MaxBytes)
	if err != nil {
		return nil, nil, nextwire.ObjectID{}, err
	}
	index, indexID, err := nextcandidate.SealPack(cut.Workspace, cut.Scope, nextwire.HistoryIndex, base.scope.key, indexPlain, b.Payload.MaxBytes, b.MaxPackBytes)
	return index, page, indexID, err
}
