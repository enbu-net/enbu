package nexttrust

import (
	"context"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/internal/nextcandidate"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
)

func candidateAuthorMembershipHistory(ctx context.Context, reader candidateObjectReader, old *candidateMembershipContext, records []*replayRecord, cut *nextwire.Anchor, key []byte, b CandidateFixtureBudget) ([][]byte, error) {
	return candidateAuthorMembershipHistoryMode(ctx, reader, old, records, cut, key, b, false)
}
func candidateAuthorMembershipHistoryMode(ctx context.Context, reader candidateObjectReader, old *candidateMembershipContext, records []*replayRecord, cut *nextwire.Anchor, key []byte, b CandidateFixtureBudget, multiDirect bool) ([][]byte, error) {
	prev := old.scope.trust.anchor
	carried := make([][]byte, 0, len(old.history)+1)
	ids := make([]nextwire.ObjectID, 0, len(old.history)+1)
	remaining := candidateBoundedHistoryMaxBytes
	for _, h := range old.history {
		if h.size > remaining {
			return nil, nextwire.ErrPayloadBudget
		}
		raw, err := reader.Get(ctx, &old.snapshotRoot, h.id, min(h.size, b.MaxPackBytes))
		if err != nil {
			return nil, err
		}
		if len(raw) != h.size {
			return nil, ErrCandidateHistoryMismatch
		}
		if _, err = checkExactPack(prev, h.id, nextwire.HistoryPage, raw, h.size); err != nil {
			return nil, err
		}
		remaining -= h.size
		carried = append(carried, raw)
		ids = append(ids, h.id)
	}
	if len(records) == 0 && cut.Keys.Generation == prev.body.Keys.Generation {
		raw, err := reader.Get(ctx, &old.snapshotRoot, prev.body.History, b.MaxPackBytes)
		if err != nil {
			return nil, err
		}
		if _, err = checkExactPack(prev, prev.body.History, nextwire.HistoryIndex, raw, b.MaxPackBytes); err != nil {
			return nil, err
		}
		cut.History = prev.body.History
		return append([][]byte{raw}, carried...), nil
	}
	if len(records) > 0 {
		page, id, err := candidateAuthorMembershipPageMode(old, records, cut, b, multiDirect)
		if err != nil {
			return nil, err
		}
		if len(page) > remaining {
			return nil, nextwire.ErrPayloadBudget
		}
		carried = append(carried, page)
		ids = append(ids, id)
	}
	idx, err := artifact.EncodeBounded(&candidateFirstHistoryIndex{Pages: ids}, b.Payload.MaxBytes)
	if err != nil {
		return nil, err
	}
	defer clear(idx)
	index, id, err := nextcandidate.SealPack(cut.Workspace, cut.Scope, nextwire.HistoryIndex, key, idx, b.Payload.MaxBytes, b.MaxPackBytes)
	if err != nil {
		return nil, err
	}
	cut.History = id
	return append([][]byte{index}, carried...), nil
}
func candidateAuthorMembershipPageMode(old *candidateMembershipContext, records []*replayRecord, cut *nextwire.Anchor, b CandidateFixtureBudget, multiDirect bool) ([]byte, nextwire.ObjectID, error) {
	if multiDirect {
		return candidateAuthorMultiMembershipHistoryPage(old, records, cut, b)
	}
	if len(records) != 1 {
		return nil, nextwire.ObjectID{}, ErrHandoverUnsupported
	}
	return candidateAuthorMembershipHistoryPage(old, records[0], cut, b)
}

func candidateAuthorMembershipHistoryPage(old *candidateMembershipContext, r *replayRecord, cut *nextwire.Anchor, b CandidateFixtureBudget) ([]byte, nextwire.ObjectID, error) {
	if len(r.changes.Edits) != 1 || r.changes.Edits[0].Value == nil {
		return nil, nextwire.ObjectID{}, ErrHandoverUnsupported
	}
	var prior *nextwire.ObjectID
	generation := old.scope.trust.anchor.body.Keys.Generation
	for i := len(old.history) - 1; i >= 0; i-- {
		if old.history[i].generation == generation {
			prior = &old.history[i].id
			break
		}
	}
	limit := min(b.Payload.MaxBytes, 64<<10)
	raw, err := artifact.EncodeBounded(&candidateFirstHistoryPage{Under: r.anchor.ref, Term: r.anchor.grant.body.Term, Seq: cut.Seq, Previous: prior, Groups: []candidateFirstHistoryGroup{{Commit: r.ref.Statement, Author: r.author, EditCount: 1, Edits: []candidateFirstHistoryEdit{{Artifact: r.changes.Edits[0].Artifact, Operation: candidateHistorySet}}}}}, limit)
	if err != nil {
		return nil, nextwire.ObjectID{}, err
	}
	defer clear(raw)
	return nextcandidate.SealPack(cut.Workspace, cut.Scope, nextwire.HistoryPage, old.scope.key, raw, limit, b.MaxPackBytes)
}

func candidateAuthorMultiMembershipHistoryPage(old *candidateMembershipContext, records []*replayRecord, cut *nextwire.Anchor, b CandidateFixtureBudget) ([]byte, nextwire.ObjectID, error) {
	under := old.scope.trust.anchor
	groups, err := candidateMembershipHistoryGroups(records, under)
	if err != nil {
		return nil, nextwire.ObjectID{}, err
	}
	previous := candidateMembershipPreviousAudience(old.history, under.body.Keys.Generation)
	raw, err := candidateMembershipCanonicalHistoryPage(&candidateFirstHistoryPage{Under: under.ref, Term: under.grant.body.Term, Seq: cut.Seq, Previous: previous}, groups)
	if err != nil {
		return nil, nextwire.ObjectID{}, err
	}
	defer clear(raw)
	limit := min(b.Payload.MaxBytes, candidateHistoryPageBytes)
	if len(raw) > limit {
		return nil, nextwire.ObjectID{}, nextwire.ErrPayloadBudget
	}
	return nextcandidate.SealPack(cut.Workspace, cut.Scope, nextwire.HistoryPage, old.scope.key, raw, limit, b.MaxPackBytes)
}
