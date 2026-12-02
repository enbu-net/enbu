package app

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"

	"github.com/enbu-net/enbu/pkg/apperr"
	"github.com/enbu-net/enbu/pkg/merge"
	"github.com/enbu-net/enbu/pkg/protocol"
	"github.com/enbu-net/enbu/pkg/storage"
	"github.com/enbu-net/enbu/pkg/wsp"
	"github.com/opencontainers/go-digest"
)

// resourceRead is the current content of one environment: every head storage
// shows, decrypted and merged against their merge base. A key the heads changed
// differently is a conflict and is absent from content until a person chooses.
type resourceRead struct {
	view      *wsp.StateView
	heads     []*wsp.VerifiedState
	content   envContent
	conflicts []merge.Conflict
}

func (r *resourceRead) parents() []digest.Digest {
	out := make([]digest.Digest, len(r.heads))
	for i, h := range r.heads {
		out[i] = h.Digest
	}
	return out
}

// loadResource verifies every revision of env that storage shows and checks it
// against what this device accepted before. It decrypts nothing.
func (s *session) loadResource(ctx context.Context, resource string, also ...digest.Digest) (*wsp.StateView, error) {
	return s.loadResourceWith(ctx, resource, false, also...)
}

func (s *session) loadResourceWith(ctx context.Context, resource string, checkUnavailable bool, also ...digest.Digest) (*wsp.StateView, error) {
	for attempt := 0; ; attempt++ {
		sv, err := wsp.LoadStates(ctx, s.store, s.view, s.workspace, resource, also...)
		if err != nil {
			return nil, wspError(err)
		}
		if sv.Graph.Len() == 0 {
			accepted, err := s.cps.State(resource)
			if err != nil {
				return nil, err
			}
			if len(accepted) > 0 {
				if attempt < acceptedRetries {
					also = append(also, accepted...)
					continue
				}
				return nil, wspError(fmt.Errorf("%w: all previously accepted revisions are missing", wsp.ErrRollback))
			}
			return sv, storageError(storage.ErrNotFound)
		}
		if err := s.loadCompacted(ctx, resource, sv, checkUnavailable); err != nil {
			return nil, err
		}
		err = s.cps.CheckStates(resource, sv.Graph, sv.Compacted.Excuses)
		if err == nil {
			return sv, nil
		}
		if !errors.Is(err, wsp.ErrRollback) || attempt == acceptedRetries {
			return nil, wspError(err)
		}
		// Another process of this device may have accepted a revision after
		// the listing above was taken. Fetch the accepted heads by name: one
		// that storage really lost is still missing, and that stays a rollback.
		accepted, err := s.cps.State(resource)
		if err != nil {
			return nil, err
		}
		also = append(append([]digest.Digest(nil), also...), accepted...)
	}
}

// acceptedRetries bounds how often loadResource reads storage again for heads
// that other processes of this device accepted meanwhile.
const acceptedRetries = 2

// ciphertextGoneError is a verified revision whose ciphertext storage no longer has.
type ciphertextGoneError struct{ rev digest.Digest }

func (e ciphertextGoneError) Error() string {
	return "the ciphertext of " + e.rev.String() + " is gone"
}

// decrypt reads the ciphertext of one verified revision, checks it is the one
// the signed State names, and decrypts it. This is the only place a revision's
// blob is transferred, so only revisions whose content is used cost anything.
func (s *session) decrypt(ctx context.Context, st *wsp.VerifiedState) (envContent, error) {
	// A merge of several heads reads the same bases for many steps.
	if m, ok := s.plain[st.Digest]; ok {
		return maps.Clone(m), nil
	}
	m, err := s.fetchAndDecrypt(ctx, st)
	if err != nil {
		return nil, err
	}
	if s.plain == nil {
		s.plain = map[digest.Digest]envContent{}
	}
	s.plain[st.Digest] = m
	return maps.Clone(m), nil
}

func (s *session) fetchAndDecrypt(ctx context.Context, st *wsp.VerifiedState) (envContent, error) {
	ciphertext, err := wsp.ReadCiphertext(ctx, s.store, st)
	// A signed state exists, so a missing blob is lost data, never an empty
	// environment. Treating it as not-found lets mutations replace its content.
	if errors.Is(err, storage.ErrNotFound) {
		return nil, wspError(fmt.Errorf("%w: ciphertext for %s is missing: %w", wsp.ErrRollback, st.Digest, errors.Join(ciphertextGoneError{st.Digest}, err)))
	}
	if err != nil {
		return nil, wspError(err)
	}
	plaintext, err := s.open(ctx, st, ciphertext)
	if err != nil {
		return nil, err
	}
	return decodeContent(plaintext)
}

// readOptions shape readResourceWith. choices settles conflicts a person has
// already decided. With record set the verified view becomes this device's
// checkpoint. check vets the view before it is merged. also names revisions
// the caller published that a stale listing may not show yet, and stranded
// those a write published below a compaction floor and writes again
// (trustedHeadsExcept).
type readOptions struct {
	choices  map[string]merge.Choice
	record   bool
	check    func(*wsp.StateView) error
	also     []digest.Digest
	stranded map[digest.Digest]bool
}

// readResource returns the merged current content of env. The heads must have
// been written by current members, except heads this device already accepted
// (so an admin can take over what a since-removed member last wrote).
func (s *session) readResource(ctx context.Context, resource string, record bool) (*resourceRead, error) {
	return s.readResourceWith(ctx, resource, readOptions{record: record})
}

// loadForRead loads resource for a read that already found the revisions in
// gone without their ciphertext, and runs the read's check.
func (s *session) loadForRead(ctx context.Context, resource string, opts readOptions, gone []digest.Digest) (*wsp.StateView, error) {
	sv, err := s.loadResourceWith(ctx, resource, opts.check != nil, opts.also...)
	if len(gone) > 0 {
		// A revision whose ciphertext went missing may be left out only
		// when a record in force removes it.
		if err = s.checkGone(ctx, resource, sv, err, gone); err != nil {
			return nil, err
		}
	}
	if sv != nil && opts.check != nil {
		if checkErr := opts.check(sv); checkErr != nil {
			return nil, checkErr
		}
	}
	return sv, err
}

// loadCompacted loads the compaction records of resource into sv when
// something is missing or the Control lists records for it.
func (s *session) loadCompacted(ctx context.Context, resource string, sv *wsp.StateView, checkUnavailable bool) error {
	if (!checkUnavailable || len(sv.Unavailable) == 0) && len(sv.Graph.Missing()) == 0 && s.cps.CheckStates(resource, sv.Graph, nil) == nil {
		// Nothing is missing, but storage keeps what records list until the
		// next compaction deletes it: those revisions are history all the
		// same, and the floors stand for them.
		if len(s.head.CompactionRecords(resource)) == 0 {
			return nil
		}
		records, err := wsp.LoadCompactions(ctx, s.store, s.head, s.workspace, resource)
		if err != nil {
			return wspError(err)
		}
		sv.Compacted = wsp.Compute(records, sv.Graph)
		return nil
	}
	records, err := s.compactions(ctx, resource)
	if err != nil {
		return err
	}
	sv.Compacted = wsp.Compute(records, sv.Graph)
	return nil
}

func (s *session) readResourceWith(ctx context.Context, resource string, opts readOptions) (*resourceRead, error) {
	// A device the policy no longer lets read may still hold an old key;
	// it reads nothing, as it will when the next write replaces the key.
	if ok, err := s.canRead(resource); err != nil {
		return nil, err
	} else if !ok {
		return nil, apperr.New(apperr.CodeAccessDenied, "you may not read this environment", nil)
	}
	var gone []digest.Digest
	for attempt := 0; ; attempt++ {
		sv, err := s.loadForRead(ctx, resource, opts, gone)
		if err != nil {
			return nil, err
		}
		r, err := s.mergeResourceHeads(ctx, resource, sv, s.trustedHeadsExcept(sv, opts.stranded), opts.choices)
		if g := (ciphertextGoneError{}); errors.As(err, &g) && attempt < acceptedRetries {
			// A compaction may have deleted a revision after the listing
			// above showed it. Read again: its record then excuses
			// the revision, and only a real loss stays a rollback.
			gone = append(gone, g.rev)
			continue
		}
		if err != nil || !opts.record {
			return r, err
		}
		err = s.cps.AcceptStates(ctx, resource, sv.Graph, sv.Compacted.Excuses, r.parents(), s.head.Digest)
		if err == nil {
			return r, nil
		}
		// Another process of this device accepted a newer head while this one
		// was reading; a fresh read includes it.
		if !errors.Is(err, wsp.ErrRollback) || attempt == acceptedRetries {
			return nil, wspError(err)
		}
	}
}

// checkGone fails a read again after a ciphertext went missing unless a
// compaction record in force removes every such revision that the new listing
// no longer shows, so a device without a checkpoint does not take the loss for
// an older or empty environment.
func (s *session) checkGone(ctx context.Context, resource string, sv *wsp.StateView, loadErr error, gone []digest.Digest) error {
	lost := wspError(fmt.Errorf("%w: ciphertext for %s is missing", wsp.ErrRollback, gone[0]))
	if errors.Is(loadErr, storage.ErrNotFound) {
		return lost
	}
	if loadErr != nil {
		return loadErr
	}
	if sv.Compacted.Removed == nil {
		records, err := s.compactions(ctx, resource)
		if err != nil {
			return err
		}
		sv.Compacted = wsp.Compute(records, sv.Graph)
	}
	for _, d := range gone {
		if !sv.Graph.Has(d) && !sv.Compacted.Excuses(d) {
			return lost
		}
	}
	return nil
}

func (s *session) mergeResource(ctx context.Context, resource string, sv *wsp.StateView, choices map[string]merge.Choice) (*resourceRead, error) {
	return s.mergeResourceHeads(ctx, resource, sv, s.trustedHeads(sv), choices)
}

func (s *session) mergeResourceHeads(ctx context.Context, resource string, sv *wsp.StateView, heads []*wsp.VerifiedState, choices map[string]merge.Choice) (*resourceRead, error) {
	if len(heads) == 0 {
		return nil, wspError(fmt.Errorf("%w: no revision of %s was written by a current member", wsp.ErrInvalid, resource))
	}
	r := &resourceRead{view: sv, heads: heads}
	plains := make([]map[string]string, len(r.heads))
	for i, h := range r.heads {
		plain, err := s.decrypt(ctx, h)
		if err != nil {
			return nil, err
		}
		plains[i] = plain
	}
	if len(plains) == 1 {
		r.content = plains[0]
		settleMetaConflicts(r)
		return r, nil
	}
	for i := range plains {
		plains[i] = explode(plains[i])
	}
	if missing := sv.MissingParents(); len(missing) > 0 {
		return nil, wspError(fmt.Errorf("%w: revision %s is missing, so the heads cannot be merged yet", wsp.ErrRollback, missing[0]))
	}
	refs := r.parents()
	// Each step merges against the bases of the next head and the heads
	// merged before it; many heads merge at once against the bases of all.
	bases := func(merged []int, next int) ([]map[string]string, error) {
		var refsOf []digest.Digest
		of := plains
		if next == merge.AllHeads {
			refsOf = sv.Graph.MergeBases(refs)
		} else {
			refsOf, of = sv.Graph.MergeBasesBetween(pick(refs, merged), refs[next]), append(pick(plains, merged), plains[next])
		}
		b, err := s.baseContents(ctx, sv, refsOf, of)
		for i := range b {
			b[i] = explode(b[i])
		}
		return b, err
	}
	merged, conflicts, err := merge.MergeHeads(plains, bases, nearerHeads(sv.Graph, refs), explodeChoices(choices, plains), mergeFileContents)
	if err != nil {
		return nil, err
	}
	if conflicts, err = s.settleSubsumed(ctx, sv, r.heads, plains, merged, conflicts); err != nil {
		return nil, err
	}
	r.content, r.conflicts = implode(merged, conflicts, plains)
	settleMetaConflicts(r)
	return r, nil
}

// trustedHeads picks the heads this device may read as current. A head must be
// written by a current member, or be one this device accepted while its author
// was a member (so an admin can take over what a since-removed member last
// wrote). A head failing both is not an error, because anyone able to write to
// storage can publish one; it is set aside and its parents stand in for it
// (protocol.TrustedHeads), so it neither injects content nor blocks reading.
func (s *session) trustedHeads(sv *wsp.StateView) []*wsp.VerifiedState {
	return s.trustedHeadsExcept(sv, nil)
}

// trustedHeadsExcept is trustedHeads that also sets aside the revisions in
// stranded: a write published them below a compaction floor and writes their
// change again above it.
func (s *session) trustedHeadsExcept(sv *wsp.StateView, stranded map[digest.Digest]bool) []*wsp.VerifiedState {
	state := func(rev string) *wsp.VerifiedState {
		if st, ok := sv.States[digest.Digest(rev)]; ok {
			return st
		}
		i := slices.IndexFunc(sv.Heads, func(h *wsp.VerifiedState) bool { return string(h.Digest) == rev })
		return sv.Heads[i]
	}
	trusted := func(rev string) bool {
		h := state(rev)
		// A stranded revision whose history is still there is merged as
		// an ordinary head: every reader may already have seen it, so the
		// write again must merge it too instead of overwriting what it
		// conflicts with.
		if stranded[h.Digest] && !parentsPresent(sv, h) {
			return false
		}
		// A revision a compaction record removes is history, even while
		// storage still shows it. A head below a floor that no record lists
		// was published while a compaction ran, and is merged.
		if !sv.Compacted.Mergeable(h.Digest) {
			return false
		}
		// A revision counts only from someone the policy let write it, when
		// they wrote it and ever since: a viewer's signature adds nothing.
		// One whose author lost that right counts only when the Control
		// that took it away vouched for it, so what a device had seen or
		// accepted changes nothing. A compaction's floor stands for the
		// history it removed.
		return wsp.AuthorIsCurrent(s.view, s.head, h) == nil && s.authorMayWrite(h) || s.vouched(h) || s.keptByCompaction(sv, h)
	}
	picked := protocol.TrustedHeads(protocol.Revisions{
		Heads: stateNames(sv.Heads),
		Parents: func(rev string) []string {
			var present []string
			for _, p := range state(rev).Parents {
				if _, ok := sv.States[p]; ok {
					present = append(present, string(p))
				}
			}
			return present
		},
		Covers: func(rev, ancestor string) bool {
			return sv.Graph.Ancestors(digest.Digest(rev))[digest.Digest(ancestor)]
		},
	}, trusted)
	out := make([]*wsp.VerifiedState, len(picked))
	for i, rev := range picked {
		out[i] = state(rev)
	}
	return out
}

func stateNames(states []*wsp.VerifiedState) []string {
	out := make([]string, len(states))
	for i, st := range states {
		out[i] = string(st.Digest)
	}
	return out
}
