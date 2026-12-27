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
	// Signed projection is unchanged, but fresh scope key protects
	// the successor Snapshot and Coverage.
	snap, cov, err := candidateAuthorProjectionWithKey(base.core, cut, key, b.Fixture)
	if err != nil {
		return nil, nil, err
	}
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
