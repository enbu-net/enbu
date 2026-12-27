package nexttrust

import (
	"context"
	"slices"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
)

func candidateMembershipHistoryIndex(ctx context.Context, reader candidateObjectReader, s *candidateAuthenticatedScope, loc *CandidateFixtureLocator, b CandidateFixtureBudget) ([]nextwire.ObjectID, *nextwire.Pack, error) {
	a := s.trust.anchor
	p, err := candidateFetchPack(ctx, reader, loc, a, a.body.History, nextwire.HistoryIndex, b.MaxPackBytes)
	if err != nil {
		return nil, nil, err
	}
	plain, err := candidateOpenPack(p, s.key, b.Payload.MaxBytes)
	if err != nil {
		return nil, nil, err
	}
	defer clear(plain)
	var index candidateFirstHistoryIndex
	if err = artifact.DecodeBounded(plain, &index, b.Payload.MaxBytes); err != nil {
		return nil, nil, err
	}
	if len(index.Pages) > CandidateBoundedHistoryLimit {
		return nil, nil, nextwire.ErrPayloadBudget
	}
	seen := make(map[nextwire.ObjectID]bool, len(index.Pages))
	for _, id := range index.Pages {
		if id == (nextwire.ObjectID{}) || seen[id] {
			return nil, nil, ErrCandidateHistoryMismatch
		}
		seen[id] = true
	}
	return index.Pages, p, nil
}
func candidateCheckMembershipHistoryIndex(ctx context.Context, reader candidateObjectReader, s *candidateAuthenticatedScope, loc *CandidateFixtureLocator, expected []candidateMembershipHistoryPage, b CandidateFixtureBudget) error {
	ids, _, err := candidateMembershipHistoryIndex(ctx, reader, s, loc, b)
	if err != nil {
		return err
	}
	if len(ids) != len(expected) {
		return ErrCandidateHistoryMismatch
	}
	for i, id := range ids {
		if expected[i].id != id {
			return ErrCandidateHistoryMismatch
		}
	}
	return nil
}
func candidateCheckMembershipHistory(ctx context.Context, reader candidateObjectReader, old *candidateMembershipContext, s *candidateAuthenticatedScope, records []*replayRecord, loc *CandidateFixtureCut, b CandidateFixtureBudget) ([]candidateMembershipHistoryPage, error) {
	a := s.trust.anchor
	prev := old.scope.trust.anchor
	ids, p, err := candidateMembershipHistoryIndex(ctx, reader, s, &loc.Snapshot, b)
	if err != nil {
		return nil, err
	}
	if len(ids) != len(old.history)+len(records) || len(records) > 1 {
		return nil, ErrCandidateHistoryMismatch
	}
	if a.body.Keys.Generation != prev.body.Keys.Generation {
		if err = candidateRejectOtherKey(p, old.scope, b); err != nil {
			return nil, err
		}
	} else if len(records) == 0 && a.body.History != prev.body.History {
		return nil, ErrCandidateHistoryMismatch
	}
	remaining := candidateBoundedHistoryMaxBytes
	for i, h := range old.history {
		if ids[i] != h.id || h.size > remaining {
			return nil, ErrCandidateHistoryMismatch
		}
		raw, err := reader.Get(ctx, &loc.Snapshot, h.id, min(b.MaxPackBytes, h.size))
		if err != nil {
			return nil, err
		}
		if len(raw) != h.size {
			return nil, ErrCandidateHistoryMismatch
		}
		if _, err = checkExactPack(a, h.id, nextwire.HistoryPage, raw, h.size); err != nil {
			return nil, err
		}
		remaining -= h.size
	}
	history := slices.Clone(old.history)
	if len(records) == 0 {
		return history, nil
	}
	r := records[0]
	id := ids[len(ids)-1]
	h, err := candidateCheckMembershipNewHistory(ctx, reader, old.scope, s, r, id, &loc.Snapshot, history, remaining, b)
	if err != nil {
		return nil, err
	}
	return append(history, *h), nil
}
func candidateCheckMembershipNewHistory(ctx context.Context, reader candidateObjectReader, old, s *candidateAuthenticatedScope, r *replayRecord, id nextwire.ObjectID, loc *CandidateFixtureLocator, history []candidateMembershipHistoryPage, remaining int, b CandidateFixtureBudget) (*candidateMembershipHistoryPage, error) {
	if len(r.changes.Edits) != 1 || r.changes.Edits[0].Value == nil {
		return nil, ErrHandoverUnsupported
	}
	a := s.trust.anchor
	generation := old.trust.anchor.body.Keys.Generation
	raw, err := reader.Get(ctx, loc, id, min(b.MaxPackBytes, remaining))
	if err != nil {
		return nil, err
	}
	p, err := checkExactPack(a, id, nextwire.HistoryPage, raw, min(b.MaxPackBytes, remaining))
	if err != nil {
		return nil, err
	}
	limit := min(b.Payload.MaxBytes, 64<<10)
	plain, err := candidateOpenPack(p, old.key, limit)
	if err != nil {
		return nil, err
	}
	defer clear(plain)
	var page candidateFirstHistoryPage
	if err = artifact.DecodeBounded(plain, &page, limit); err != nil {
		return nil, err
	}
	var previous *nextwire.ObjectID
	for i := len(history) - 1; i >= 0; i-- {
		if history[i].generation == generation {
			previous = &history[i].id
			break
		}
	}
	if _, err = candidateVerifiedBoundedHistory(&page, previous, r, a); err != nil {
		return nil, err
	}
	if generation != a.body.Keys.Generation {
		if err = candidateRejectOtherKey(p, s, b); err != nil {
			return nil, err
		}
	}
	return &candidateMembershipHistoryPage{id: id, size: len(raw), generation: generation}, nil
}
