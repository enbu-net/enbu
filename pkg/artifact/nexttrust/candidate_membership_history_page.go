package nexttrust

import (
	"bytes"
	"errors"
	"slices"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
)

const (
	candidateHistoryDelete     = "delete"
	candidateHistoryPageGroups = 64
	candidateHistoryPageEdits  = 1024
	candidateHistoryPageBytes  = 64 << 10
)

// candidateMembershipHistoryGroups derives a display summary exclusively
// from the selected independently authenticated direct records that the
// caller has already verified were all applied by the whole-Commit
// replay. It does not determine data acceptance or pruning.
func candidateMembershipHistoryGroups(records []*replayRecord, under *AnchorProof) ([]candidateFirstHistoryGroup, error) {
	if under == nil || !under.valid() || len(records) == 0 {
		return nil, artifact.ErrInvalid
	}
	groups := make([]candidateFirstHistoryGroup, 0, len(records))
	for _, r := range records {
		if !r.valid() || r.anchor.ref != under.ref || r.changes.ObservedAnchor != under.ref || r.changes.Origin != nil || len(r.changes.Edits) == 0 {
			return nil, ErrHandoverUnsupported
		}
		g := candidateFirstHistoryGroup{Commit: r.ref.Statement, Author: r.author, EditCount: uint64(len(r.changes.Edits))}
		// The exact signed edit count is already known. Never duplicate
		// a detail list that cannot fit by the fixed described-edit cap.
		if len(r.changes.Edits) > candidateHistoryPageEdits {
			groups = append(groups, g)
			continue
		}
		g.Edits = make([]candidateFirstHistoryEdit, 0, len(r.changes.Edits))
		for i := range r.changes.Edits {
			e := &r.changes.Edits[i]
			op := candidateHistorySet
			if e.Value == nil {
				op = candidateHistoryDelete
			}
			g.Edits = append(g.Edits, candidateFirstHistoryEdit{Artifact: e.Artifact, Operation: op})
		}
		groups = append(groups, g)
	}
	return groups, nil
}

// candidateMembershipCanonicalHistoryPage implements the #932
// display-only one-page/cut policy. Sort by statement digest, never
// reorder signed edits. A group too large alone keeps its exact
// edit-count and nil detail. Drop only a whole prefix to meet the
// fixed protocol summary caps; these caps are not data replay caps.
// The reported time, if any, is not evidence of when edits occurred.
func candidateMembershipCanonicalHistoryPage(template *candidateFirstHistoryPage, full []candidateFirstHistoryGroup) ([]byte, error) {
	if template == nil || len(full) == 0 || template.Omitted != 0 || len(template.Groups) != 0 {
		return nil, artifact.ErrInvalid
	}
	header := *template
	groups := slices.Clone(full)
	slices.SortFunc(groups, func(a, b candidateFirstHistoryGroup) int { return bytes.Compare(a.Commit[:], b.Commit[:]) })
	if err := candidateValidateMembershipHistoryGroups(groups); err != nil {
		return nil, err
	}
	// At most 64 groups can survive. Prefix omission never exposes
	// details of a discarded group and doesn't need to encode them.
	start := max(0, len(groups)-candidateHistoryPageGroups)
	detailed := 0
	for i := start; i < len(groups); i++ {
		n, err := candidateBoundMembershipHistoryDetail(&header, &groups[i])
		if err != nil {
			return nil, err
		}
		detailed += n
	}
	for detailed > candidateHistoryPageEdits {
		detailed -= len(groups[start].Edits)
		start++
	}
	for start < len(groups) {
		header.Omitted = uint64(start)
		header.Groups = groups[start:]
		raw, err := artifact.EncodeBounded(&header, candidateHistoryPageBytes)
		if err == nil {
			return raw, nil
		}
		if !errors.Is(err, artifact.ErrInvalid) {
			return nil, err
		}
		start++
	}
	// Even one count-only group is far below the normative limit.
	// Reaching this means invalid/internal data, never omit all groups.
	return nil, ErrCandidateHistoryMismatch
}

func candidateValidateMembershipHistoryGroups(groups []candidateFirstHistoryGroup) error {
	for i := range groups {
		g := &groups[i]
		if g.EditCount == 0 || (g.Edits == nil && g.EditCount <= candidateHistoryPageEdits) || (g.Edits != nil && g.EditCount != uint64(len(g.Edits))) || g.Origin != nil || i > 0 && groups[i-1].Commit == g.Commit {
			return ErrCandidateHistoryMismatch
		}
		for _, e := range g.Edits {
			if e.Operation != candidateHistorySet && e.Operation != candidateHistoryDelete {
				return ErrCandidateHistoryMismatch
			}
		}
	}
	return nil
}
func candidateBoundMembershipHistoryDetail(header *candidateFirstHistoryPage, g *candidateFirstHistoryGroup) (int, error) {
	if g.Edits == nil || len(g.Edits) > candidateHistoryPageEdits {
		g.Edits = nil
		return 0, nil
	}
	single := *header
	single.Groups = []candidateFirstHistoryGroup{*g}
	// A complete group that cannot fit a page alone keeps count only.
	raw, err := artifact.EncodeBounded(&single, candidateHistoryPageBytes)
	if err != nil {
		if !errors.Is(err, artifact.ErrInvalid) {
			return 0, err
		}
		g.Edits = nil
		return 0, nil
	}
	clear(raw)
	return len(g.Edits), nil
}

func candidateMembershipPreviousAudience(history []candidateMembershipHistoryPage, generation uint64) *nextwire.ObjectID {
	for _, h := range slices.Backward(history) {
		if h.generation == generation {
			id := h.id
			return &id
		}
	}
	return nil
}
