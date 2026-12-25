package nexttrust

import (
	"bytes"
	"sort"

	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
)

// Verify higher skip references only to exact still-retained positions.
// An omitted older chain is never inferred or fetched by scanning.
func (s *candidateSequenceState) checkRetainedLinks(cut *AnchorProof) (int, error) {
	if len(s.entries) == 0 {
		return 0, ErrLink
	}
	oldest := s.entries[0].anchor.body.Seq
	for i, ref := range cut.body.Keys.Skips {
		seq := cut.body.Seq - (uint64(1) << i)
		if seq >= oldest {
			at := seq - oldest
			if at >= uint64(len(s.entries)) || s.entries[at].anchor.ref != ref {
				return 0, ErrReference
			}
		}
	}
	if cut.body.Horizon == nil {
		return len(s.entries), nil
	}
	for i := range s.entries {
		if s.entries[i].anchor.ref == *cut.body.Horizon {
			return i, nil
		}
	}
	// Horizon cannot move backward to an omitted ancestor, or forward
	// to an unknown reference. We have no exact evidence for that suffix.
	return 0, ErrReference
}

func (s *candidateSequenceState) advanceRetained(start int, checked *candidateVerifiedCut, b *CandidateFixtureSequenceBudget) (int, error) {
	n := len(s.entries) - start + 1
	if n > b.MaxRetainedAnchors {
		return 0, nextwire.ErrPayloadBudget
	}
	total := len(checked.delta.Covered)
	if total > b.MaxRetainedReceipts {
		return 0, nextwire.ErrPayloadBudget
	}
	for i := start; i < len(s.entries); i++ {
		k := len(s.entries[i].covered)
		if k > b.MaxRetainedReceipts-total {
			return 0, nextwire.ErrPayloadBudget
		}
		total += k
	}
	// Copy only the kept bounded suffix, not the lifetime history. The
	// discarded observations are not storage deletes or void receipts.
	next := make([]candidateSequenceEntry, 0, n)
	next = append(next, s.entries[start:]...)
	next = append(next, candidateSequenceEntry{anchor: checked.anchor, covered: checked.delta.Covered})
	s.entries = next
	return total, nil
}
func (s *candidateSequenceState) observeLate(query *CandidateFixtureLateQuery) CandidateFixtureLateState {
	for i := range s.entries {
		if s.entries[i].anchor.ref != query.MadeUnder {
			continue
		}
		if i+1 == len(s.entries) {
			return CandidateLateCurrent
		}
		ids := s.entries[i+1].covered
		n := sort.Search(len(ids), func(i int) bool { return bytes.Compare(ids[i][:], query.Statement[:]) >= 0 })
		if n < len(ids) && ids[n] == query.Statement {
			return CandidateLateListed
		}
		return CandidateLateNotListed
	}
	// A behind-horizon or unverified Anchor is unknown, not void,
	// rejected, or definitely uncovered. We do not fetch old history.
	return CandidateLateUnknown
}
