package app

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	agecrypto "filippo.io/age"
	"github.com/enbu-net/enbu/pkg/apperr"
	"github.com/enbu-net/enbu/pkg/merge"
	"github.com/enbu-net/enbu/pkg/storage"
	"github.com/enbu-net/enbu/pkg/wsp"
	"github.com/opencontainers/go-digest"
)

// resourceRead is the current content of one environment: every head storage
// shows, decrypted and merged against their merge base. A key the heads changed
// differently is a conflict and is absent from secrets until a person chooses.
type resourceRead struct {
	view      *wsp.StateView
	heads     []*wsp.VerifiedState
	secrets   map[string]string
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
		// Load compaction records only when something is missing.
		if (checkUnavailable && len(sv.Unavailable) > 0) || len(sv.Graph.Missing()) > 0 || s.cps.CheckStates(resource, sv.Graph, nil) != nil {
			records, err := s.compactions(ctx, resource)
			if err != nil {
				return nil, err
			}
			sv.Compacted = wsp.Compute(records, sv.Graph)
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

// ciphertextGone is a verified revision whose ciphertext storage no longer has.
type ciphertextGone struct{ rev digest.Digest }

func (e ciphertextGone) Error() string { return "the ciphertext of " + e.rev.String() + " is gone" }

// decrypt reads the ciphertext of one verified revision, checks it is the one
// the signed State names, and decrypts it. This is the only place a revision's
// blob is transferred, so only revisions whose content is used cost anything.
func (s *session) decrypt(ctx context.Context, st *wsp.VerifiedState) (map[string]string, error) {
	// A merge of several heads reads the same bases for many steps.
	if m, ok := s.plain[st.Digest]; ok {
		return maps.Clone(m), nil
	}
	m, err := s.fetchAndDecrypt(ctx, st)
	if err != nil {
		return nil, err
	}
	if s.plain == nil {
		s.plain = map[digest.Digest]map[string]string{}
	}
	s.plain[st.Digest] = m
	return maps.Clone(m), nil
}

func (s *session) fetchAndDecrypt(ctx context.Context, st *wsp.VerifiedState) (map[string]string, error) {
	ciphertext, err := wsp.ReadCiphertext(ctx, s.store, st)
	// A signed state exists, so a missing blob is lost data, never an empty
	// environment. Treating it as not-found lets mutations replace its secrets.
	if errors.Is(err, storage.ErrNotFound) {
		return nil, wspError(fmt.Errorf("%w: ciphertext for %s is missing: %w", wsp.ErrRollback, st.Digest, errors.Join(ciphertextGone{st.Digest}, err)))
	}
	if err != nil {
		return nil, wspError(err)
	}
	plaintext, err := s.open(ctx, st, ciphertext)
	if err != nil {
		return nil, err
	}
	return decodeSecrets(plaintext)
}

// readResource returns the merged current content of env. The heads must have
// been written by current members, except heads this device already accepted
// (so an admin can take over what a since-removed member last wrote). choices
// settles conflicts a person has already decided. With record set the verified
// view becomes this device's checkpoint.
func (s *session) readResource(ctx context.Context, resource string, choices map[string]merge.Choice, record bool, also ...digest.Digest) (*resourceRead, error) {
	return s.readResourceChecked(ctx, resource, choices, record, nil, also...)
}

func (s *session) readResourceChecked(ctx context.Context, resource string, choices map[string]merge.Choice, record bool, check func(*wsp.StateView) error, also ...digest.Digest) (*resourceRead, error) {
	// A device the policy no longer lets read may still hold an old key;
	// it reads nothing, as it will when the next write replaces the key.
	if ok, err := s.canRead(resource); err != nil {
		return nil, err
	} else if !ok {
		return nil, apperr.New(apperr.CodeAccessDenied, "you may not read this environment", nil)
	}
	var gone []digest.Digest
	for attempt := 0; ; attempt++ {
		sv, err := s.loadResourceWith(ctx, resource, check != nil, also...)
		if len(gone) > 0 {
			// A revision whose ciphertext went missing may be left out only
			// when a record in force removes it.
			if err = s.checkGone(ctx, resource, sv, err, gone); err != nil {
				return nil, err
			}
		}
		if sv != nil && check != nil {
			if checkErr := check(sv); checkErr != nil {
				return nil, checkErr
			}
		}
		if err != nil {
			return nil, err
		}
		r, err := s.mergeResource(ctx, resource, sv, choices)
		if g := (ciphertextGone{}); errors.As(err, &g) && attempt < acceptedRetries {
			// A compaction may have deleted a revision after the listing
			// above showed it. Read again: its record then excuses
			// the revision, and only a real loss stays a rollback.
			gone = append(gone, g.rev)
			continue
		}
		if err != nil || !record {
			return r, err
		}
		err = s.cps.AcceptStates(resource, sv.Graph, sv.Compacted.Excuses, r.parents(), s.head.Digest)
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
	accepted, err := s.cps.Accepted(resource)
	if err != nil {
		return nil, err
	}
	return s.mergeResourceHeads(ctx, resource, sv, s.trustedHeads(sv, accepted), choices)
}

func (s *session) mergeResourceHeads(ctx context.Context, resource string, sv *wsp.StateView, heads []*wsp.VerifiedState, choices map[string]merge.Choice) (*resourceRead, error) {
	if len(heads) == 0 {
		return nil, wspError(fmt.Errorf("%w: no revision of %s was written by a current member", wsp.ErrInvalid, resource))
	}
	r := &resourceRead{view: sv, heads: heads}
	maps := make([]map[string]string, len(r.heads))
	for i, h := range r.heads {
		secrets, err := s.decrypt(ctx, h)
		if err != nil {
			return nil, err
		}
		maps[i] = secrets
	}
	if len(maps) == 1 {
		r.secrets = maps[0]
	} else {
		for i := range maps {
			maps[i] = explode(maps[i])
		}
		if missing := sv.MissingParents(); len(missing) > 0 {
			return nil, wspError(fmt.Errorf("%w: revision %s is missing, so the heads cannot be merged yet", wsp.ErrRollback, missing[0]))
		}
		refs := r.parents()
		if len(maps) > merge.MaxFoldHeads {
			bases, err := s.baseContents(ctx, sv, sv.Graph.MergeBases(refs), maps)
			if err != nil {
				return nil, err
			}
			for i := range bases {
				bases[i] = explode(bases[i])
			}
			r.secrets, r.conflicts = merge.MergeWith(bases, maps, explodeChoices(choices, maps), mergeFileContents)
			r.secrets, r.conflicts = implode(r.secrets, r.conflicts, maps)
			settleMetaConflicts(r)
			return r, nil
		}
		// Heads are merged one at a time, each against its bases with the
		// heads merged before it.
		secrets, conflicts, err := merge.FoldWith(maps, func(merged []int, next int) ([]map[string]string, error) {
			bases, err := s.baseContents(ctx, sv, sv.Graph.MergeBasesBetween(pick(refs, merged), refs[next]), append(pick(maps, merged), maps[next]))
			for i := range bases {
				bases[i] = explode(bases[i])
			}
			return bases, err
		}, nearerHeads(sv.Graph, refs), explodeChoices(choices, maps), mergeFileContents)
		if err != nil {
			return nil, err
		}
		r.secrets, r.conflicts = implode(secrets, conflicts, maps)
	}
	settleMetaConflicts(r)
	return r, nil
}

// baseContents decrypts the merge bases refs of heads. After a criss-cross
// merge the bases are merged first, as git's recursive strategy does. Each base
// on its own would count a change only some bases contain as one the heads
// made, a conflict nobody caused. Bases that conflict themselves fall back to
// requiring agreement against each one.
func (s *session) baseContents(ctx context.Context, sv *wsp.StateView, refs []digest.Digest, heads []map[string]string) ([]map[string]string, error) {
	if len(refs) == 0 && len(sv.Graph.Missing()) > 0 {
		// Heads that share no revision the view holds, in a view whose
		// history a compaction cut, may share one that it deleted: a head
		// a compaction never saw, or one built on a floor it was removing.
		// An empty base would read a deletion on one side as unchanged.
		// Requiring agreement against every head as a possible base keeps
		// each differing value as a conflict for a person to settle.
		return heads, nil
	}
	if len(refs) > 1 {
		virtual, ok, err := s.virtualBase(ctx, sv, refs)
		if err != nil {
			return nil, err
		}
		if ok {
			return []map[string]string{virtual}, nil
		}
	}
	var bases []map[string]string
	for _, b := range refs {
		m, err := s.decrypt(ctx, sv.States[b])
		var noMatch *agecrypto.NoIdentityMatchError
		if errors.As(err, &noMatch) {
			// A new member can read current heads without having the key
			// for their pre-join base. Requiring agreement against every
			// head as a possible base preserves all differing values as
			// conflicts; an empty base could silently lose a deletion.
			bases = append(bases, heads...)
			continue
		}
		if err != nil {
			return nil, err
		}
		bases = append(bases, m)
	}
	return bases, nil
}

// nearerHeads compares, for merge.FoldWith, how much history a head at refs
// shares with heads already merged: by their common ancestors, so a head that
// only carried a value forward from a revision another head built on is merged
// with that head first, against that revision.
func nearerHeads(g *wsp.Graph, refs []digest.Digest) merge.Nearer {
	ancestors := make([]map[digest.Digest]bool, len(refs))
	for i, r := range refs {
		ancestors[i] = g.Ancestors(r)
	}
	common := func(merged []int, next int) map[digest.Digest]bool {
		out := map[digest.Digest]bool{}
		for d := range ancestors[next] {
			for _, m := range merged {
				if ancestors[m][d] {
					out[d] = true
					break
				}
			}
		}
		return out
	}
	return func(merged []int, x int, other []int, y int) bool {
		near, far := common(merged, x), common(other, y)
		if len(near) <= len(far) {
			return false
		}
		for d := range far {
			if !near[d] {
				return false
			}
		}
		return true
	}
}

// pick returns the elements of xs at indices.
func pick[T any](xs []T, indices []int) []T {
	out := make([]T, len(indices))
	for i, j := range indices {
		out[i] = xs[j]
	}
	return out
}

// errNoVirtualBase stops a fold whose inner bases cannot be merged.
var errNoVirtualBase = errors.New("no virtual base")

// virtualBase is the merged content of refs, merging their own bases the same
// way. ok is false when refs conflict or one of them cannot be decrypted.
func (s *session) virtualBase(ctx context.Context, sv *wsp.StateView, refs []digest.Digest) (map[string]string, bool, error) {
	contents := make([]map[string]string, len(refs))
	for i, ref := range refs {
		m, err := s.decrypt(ctx, sv.States[ref])
		var noMatch *agecrypto.NoIdentityMatchError
		if errors.As(err, &noMatch) {
			return nil, false, nil
		}
		if err != nil {
			return nil, false, err
		}
		contents[i] = m
	}
	if len(contents) == 1 {
		return contents[0], true, nil
	}
	// Merge the bases by variable, as the heads are: a line merge of two
	// .env files that changed neighbouring variables would conflict.
	for i := range contents {
		contents[i] = explode(contents[i])
	}
	if len(contents) > merge.MaxFoldHeads {
		return nil, false, nil
	}
	// The bases are merged a ref at a time too, each against its own
	// bases with the refs merged before it.
	merged, conflicts, err := merge.FoldWith(contents, func(done []int, next int) ([]map[string]string, error) {
		inner := sv.Graph.MergeBasesBetween(pick(refs, done), refs[next])
		if len(inner) == 0 {
			return nil, nil
		}
		base, ok, err := s.virtualBase(ctx, sv, inner)
		if err == nil && !ok {
			err = errNoVirtualBase
		}
		if err != nil {
			return nil, err
		}
		return []map[string]string{explode(base)}, nil
	}, nearerHeads(sv.Graph, refs), nil, mergeFileContents)
	if errors.Is(err, errNoVirtualBase) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	merged, conflicts = implode(merged, conflicts, contents)
	return merged, len(conflicts) == 0, nil
}

// parentsPresent reports whether storage still holds every parent of h.
func parentsPresent(sv *wsp.StateView, h *wsp.VerifiedState) bool {
	for _, p := range h.Parents {
		if _, ok := sv.States[p]; !ok {
			return false
		}
	}
	return true
}

// trustedHeads picks the heads this device may read as current. A head must be
// written by a current member, or be one this device accepted while its author
// was a member (so an admin can take over what a since-removed member last
// wrote). A head failing both is not an error, because anyone able to write to
// storage can publish one; it is set aside and its parents stand in for it, so
// it neither injects content nor blocks reading.
func (s *session) trustedHeads(sv *wsp.StateView, accepted wsp.StateAcceptance) []*wsp.VerifiedState {
	trusted := func(h *wsp.VerifiedState) bool {
		// A revision this call published below a compaction floor is
		// written again above it, so it is set aside here, unless its
		// history is still there: then every reader merges it as an
		// ordinary head and may already have seen it, so the write again
		// must merge it too instead of overwriting what it conflicts with.
		if s.stranded[h.Digest] && !parentsPresent(sv, h) {
			return false
		}
		// A revision a compaction record removes is history, even while
		// storage still shows it. A head below a floor that no record lists
		// was published while a compaction ran, and is merged.
		if !sv.Compacted.Mergeable(h.Digest) {
			return false
		}
		// A returning device cannot carry its old accepted branches across
		// its own removal. A continuously present observer may still take
		// over a revision it accepted before the author's removal.
		// A revision counts only from someone the policy let write it, when
		// they wrote it and now: a viewer's signature adds nothing.
		// A device that could write when it accepted the head and lost
		// that right in between may not keep it: it would bring back, as
		// its own, a revision the change set aside for every other reader.
		// A reader that never wrote keeps what it accepted.
		return wsp.AuthorIsCurrent(s.view, s.head, h) == nil && s.authorMayWrite(h) ||
			slices.Contains(accepted.Heads, h.Digest) && s.view.MembershipUnbroken(s.head.Digest, accepted.Control, s.self()) &&
				!s.lostWriteSince(accepted.Control, s.self(), h.Resource)
	}
	var heads []*wsp.VerifiedState
	seen := map[digest.Digest]bool{}
	queue := slices.Clone(sv.Heads)
	for len(queue) > 0 {
		h := queue[0]
		queue = queue[1:]
		if seen[h.Digest] {
			continue
		}
		seen[h.Digest] = true
		if trusted(h) {
			heads = append(heads, h)
			continue
		}
		for _, p := range h.Parents {
			if parent, ok := sv.States[p]; ok {
				queue = append(queue, parent)
			}
		}
	}
	// A parent that stands in for a set-aside head may already be covered by another head.
	var out []*wsp.VerifiedState
	for _, h := range heads {
		covered := false
		for _, other := range heads {
			if other.Digest != h.Digest && sv.Graph.Ancestors(other.Digest)[h.Digest] {
				covered = true
				break
			}
		}
		if !covered {
			out = append(out, h)
		}
	}
	slices.SortFunc(out, func(a, b *wsp.VerifiedState) int { return strings.Compare(string(a.Digest), string(b.Digest)) })
	return out
}
