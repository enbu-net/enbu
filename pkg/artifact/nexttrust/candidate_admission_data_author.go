package nexttrust

import (
	"context"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/internal/nextcandidate"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
)

func candidateAuthorAdmissionData(ctx context.Context, reader candidateObjectReader, base *candidateFirstCutBase, commit *CandidateFixtureLocator, cut *nextwire.Anchor, key []byte, b CandidateFirstCutBudget) ([][]byte, []byte, error) {
	chunks, err := candidateAuthorCutChunks(ctx, reader, base.scope, base.core, commit, b)
	if err != nil {
		return nil, nil, err
	}
	// Signed replay projection is unchanged, but new scope key and
	// randomized encryption protect the successor Snapshot/Coverage.
	plain, err := nextwire.EncodeSnapshot(base.core.live, b.Fixture.Payload)
	if err != nil {
		return nil, nil, err
	}
	defer clear(plain)
	snap, id, err := nextcandidate.SealPack(cut.Workspace, cut.Scope, nextwire.Snapshot, key, plain, b.Fixture.Payload.MaxBytes, b.Fixture.MaxPackBytes)
	if err != nil {
		return nil, nil, err
	}
	cut.Snapshot = id
	cut.SnapshotDigest, err = nextwire.SuppliedSnapshotDigest(base.core.live, cut.Scope, key, b.Fixture.Payload)
	if err != nil {
		return nil, nil, err
	}
	covPlain, err := nextwire.EncodeCoverageDelta(&nextwire.CoverageDelta{Covered: base.core.applied, Handles: []nextwire.StatementID{}}, b.Fixture.Payload)
	if err != nil {
		return nil, nil, err
	}
	defer clear(covPlain)
	cov, ref, err := nextcandidate.SealPack(cut.Workspace, cut.Scope, nextwire.Coverage, key, covPlain, b.Fixture.Payload.MaxBytes, b.Fixture.MaxPackBytes)
	if err != nil {
		return nil, nil, err
	}
	cut.Coverage = ref
	index, page, err := candidateAuthorAdmissionHistory(base, cut, key, b.Fixture)
	if err != nil {
		return nil, nil, err
	}
	return append([][]byte{snap, index, page}, chunks...), cov, nil
}
func candidateAuthorAdmissionHistory(base *candidateFirstCutBase, cut *nextwire.Anchor, newKey []byte, b CandidateFixtureBudget) ([]byte, []byte, error) {
	r := base.record
	limit := min(b.Payload.MaxBytes, 64<<10)
	plain, err := artifact.EncodeBounded(&candidateFirstHistoryPage{Under: r.anchor.ref, Term: r.anchor.grant.body.Term, Seq: cut.Seq, Groups: []candidateFirstHistoryGroup{{Commit: r.ref.Statement, Author: r.author, EditCount: 1, Edits: []candidateFirstHistoryEdit{{Artifact: r.changes.Edits[0].Artifact, Operation: candidateHistorySet}}}}}, limit)
	if err != nil {
		return nil, nil, err
	}
	defer clear(plain)
	// Accepted under the old Anchor: the newly admitted reader cannot
	// decrypt this history summary even though it sees current material.
	page, id, err := nextcandidate.SealPack(cut.Workspace, cut.Scope, nextwire.HistoryPage, base.scope.key, plain, limit, b.MaxPackBytes)
	if err != nil {
		return nil, nil, err
	}
	idxPlain, err := artifact.EncodeBounded(&candidateFirstHistoryIndex{Pages: []nextwire.ObjectID{id}}, b.Payload.MaxBytes)
	if err != nil {
		return nil, nil, err
	}
	defer clear(idxPlain)
	index, ref, err := nextcandidate.SealPack(cut.Workspace, cut.Scope, nextwire.HistoryIndex, newKey, idxPlain, b.Payload.MaxBytes, b.MaxPackBytes)
	if err != nil {
		return nil, nil, err
	}
	cut.History = ref
	return index, page, nil
}
