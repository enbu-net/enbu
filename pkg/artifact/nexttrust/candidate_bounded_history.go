package nexttrust

import (
	"bytes"
	"context"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
)

func (s *candidateBoundedState) historyIDs() []nextwire.ObjectID {
	ids := make([]nextwire.ObjectID, len(s.history))
	for i := range s.history {
		ids[i] = s.history[i].id
	}
	return ids
}
func (s *candidateBoundedState) previousHistory() *nextwire.ObjectID {
	if len(s.history) == 0 {
		return nil
	}
	id := s.history[len(s.history)-1].id
	return &id
}
func (s *candidateBoundedState) readBoundedHistory(ctx context.Context, reader candidateObjectReader, r *replayRecord, cut *AnchorProof, loc *CandidateFixtureLocator, b CandidateBoundedBudget) (*candidateBoundedHistory, error) {
	fb := b.Fixture
	raw, err := candidateSecondHistoryPlain(ctx, reader, s.scope, cut, loc, cut.body.History, nextwire.HistoryIndex, fb.Payload.MaxBytes, fb)
	if err != nil {
		return nil, err
	}
	defer clear(raw)
	var index candidateFirstHistoryIndex
	if err := artifact.DecodeBounded(raw, &index, fb.Payload.MaxBytes); err != nil {
		return nil, err
	}
	n := len(s.history)
	if len(index.Pages) != n+1 {
		return nil, ErrCandidateHistoryMismatch
	}
	for i := range s.history {
		if index.Pages[i] != s.history[i].id || index.Pages[n] == s.history[i].id {
			return nil, ErrCandidateHistoryMismatch
		}
	}
	id := index.Pages[n]
	limit := min(fb.Payload.MaxBytes, 64<<10)
	packLimit := min(fb.MaxPackBytes, limit+512)
	wire, err := reader.Get(ctx, loc, id, packLimit)
	if err != nil {
		return nil, err
	}
	if len(wire) > b.MaxHistoryBytes-s.historyBytes {
		return nil, nextwire.ErrPayloadBudget
	}
	pack, err := checkExactPack(cut, id, nextwire.HistoryPage, wire, packLimit)
	if err != nil {
		return nil, err
	}
	plain, err := candidateOpenPack(pack, s.scope.key, limit)
	if err != nil {
		return nil, err
	}
	defer clear(plain)
	var page candidateFirstHistoryPage
	if err := artifact.DecodeBounded(plain, &page, limit); err != nil {
		return nil, err
	}
	entry, err := candidateVerifiedBoundedHistory(&page, s.previousHistory(), r, cut)
	if err != nil {
		return nil, err
	}
	return &candidateBoundedHistory{id: id, wire: wire, size: len(wire), entry: *entry}, nil
}
func candidateVerifiedBoundedHistory(page *candidateFirstHistoryPage, prev *nextwire.ObjectID, r *replayRecord, cut *AnchorProof) (*CandidateVerifiedHistoryEntry, error) {
	if page.Under != r.anchor.ref || page.Term != cut.grant.body.Term || page.Seq != cut.body.Seq ||
		!candidateSameHistoryReference(page.Previous, prev) || page.AcceptedAt != nil || page.Omitted != 0 || len(page.Groups) != 1 {
		return nil, ErrCandidateHistoryMismatch
	}
	g := &page.Groups[0]
	if g.Commit != r.ref.Statement || g.Author != r.author || g.Origin != nil || g.EditCount != 1 || len(g.Edits) != 1 ||
		g.Edits[0].Artifact != r.changes.Edits[0].Artifact || g.Edits[0].Operation != candidateHistorySet {
		return nil, ErrCandidateHistoryMismatch
	}
	return &CandidateVerifiedHistoryEntry{Under: page.Under, Term: page.Term, Sequence: page.Seq, Commit: g.Commit, Author: g.Author, Artifact: g.Edits[0].Artifact, Operation: CandidateHistorySet}, nil
}
func candidateSameHistoryReference(a, b *nextwire.ObjectID) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return *a == *b
}

// Each introduced page was already decrypted and audited at its actual
// accepted cut. Only current exact ownership needs rereading older
// ciphertext, not decrypting it again or loading every intermediate
// copy. Intermediate old-page availability is not claimed.
func (s *candidateBoundedState) checkFinalHistoryOwnership(ctx context.Context, reader candidateObjectReader, b CandidateFixtureBudget) error {
	for i := range len(s.history) - 1 {
		prev := &s.history[i]
		wire, err := reader.Get(ctx, &s.latest, prev.id, min(b.MaxPackBytes, prev.size))
		if err != nil {
			return err
		}
		if len(wire) != prev.size {
			return ErrCandidateHistoryMismatch
		}
		if prev.wire != nil {
			if !bytes.Equal(wire, prev.wire) {
				return ErrCandidateHistoryMismatch
			}
		} else {
			// Already authenticated opaque prior page ID/size; exact
			// bytes now held by the new root, no repeated decryption.
			if _, err := checkExactPack(s.scope.trust.anchor, prev.id, nextwire.HistoryPage, wire, prev.size); err != nil {
				return err
			}
		}
	}
	return nil
}
