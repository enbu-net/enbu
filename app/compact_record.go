package app

import (
	"context"
	"errors"
	"slices"

	"github.com/enbu-net/enbu/pkg/apperr"
	"github.com/enbu-net/enbu/pkg/storage"
	"github.com/enbu-net/enbu/pkg/wsp"
	"github.com/opencontainers/go-digest"
)

// recordCompaction publishes the records of removed, and the Control listing
// them, before anything is deleted: a device must never see a revision it
// accepted gone without the record that excuses it. It returns the records
// the new ones replace.
func (s *session) recordCompaction(ctx context.Context, resource string, graph *wsp.Graph, floor digest.Digest, kept map[digest.Digest]bool, removed []digest.Digest) ([]digest.Digest, error) {
	if len(removed) == 0 {
		return nil, nil
	}
	if !storage.CanDelete(s.store) {
		return nil, apperr.New(apperr.CodeInvalidArgument, msgCannotDelete, nil)
	}
	list, replaced, err := s.consolidate(ctx, resource, graph, kept, removed)
	if err != nil {
		return nil, err
	}
	published, err := s.publishCompaction(ctx, resource, floor, list)
	if err != nil {
		return nil, err
	}
	// A record identical to one published now is not replaced by it.
	replaced = slices.DeleteFunc(replaced, func(d digest.Digest) bool { return slices.Contains(published, d) })
	if err := s.registerCompaction(ctx, resource, replaced, published); err != nil {
		return nil, err
	}
	return replaced, nil
}

// checkLateWrites returns the revisions in scope that failed to verify, to
// delete with the removed ones, and stops when a revision the listing shows
// beyond the read builds on what is being deleted.
func (s *session) checkLateWrites(ctx context.Context, resource, scope string, sv *wsp.StateView, kept map[digest.Digest]bool, removed []digest.Digest) ([]digest.Digest, error) {
	// List after the records. A revision published since the read above may
	// be built on what they remove: its author writes again above the floor
	// once it sees the records, and one this listing shows stops the
	// deletions, so readers merge it against its merge base. A listing may
	// lag, with no bound, so a revision can escape both; readers then merge
	// it against every head as a possible base, and nothing is lost.
	// Revisions that failed to verify carry no authority and need no record,
	// but they take space and count against the listing too.
	listed, err := s.store.Discover(ctx, storage.KindState, scope)
	if err != nil {
		return nil, storageError(err)
	}
	var junk []digest.Digest
	var late []*wsp.VerifiedState
	for _, d := range listed {
		if _, verified := sv.States[d]; verified || kept[d] {
			continue
		}
		st, bad, err := s.judge(ctx, resource, scope, d)
		if errors.Is(err, wsp.ErrUnknownStateControl) {
			// Signed under a Control newer than this session's: it may be a
			// late write on what the records remove.
			return nil, apperr.New(apperr.CodeConflict, "the environment changed while compacting; run compaction again", nil)
		}
		if err != nil {
			return nil, err
		}
		if bad {
			junk = append(junk, d)
		}
		if st != nil {
			late = append(late, st)
		}
	}
	deleting := map[digest.Digest]bool{}
	for _, d := range append(slices.Clone(removed), junk...) {
		deleting[d] = true
	}
	for _, st := range late {
		if slices.ContainsFunc(st.Parents, func(p digest.Digest) bool { return deleting[p] }) {
			return nil, apperr.New(apperr.CodeConflict, "the environment changed while compacting; run compaction again", nil)
		}
	}
	return junk, nil
}
