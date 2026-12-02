package app

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/enbu-net/enbu/pkg/apperr"
	"github.com/enbu-net/enbu/pkg/storage"
	"github.com/enbu-net/enbu/pkg/wsp"
	"github.com/opencontainers/go-digest"
)

// CompactResult says what a compaction removed.
type CompactResult struct {
	Kept    int `json:"kept"`    // revisions kept: the latest ones and what they merged
	Removed int `json:"removed"` // revisions deleted from storage
}

// CompactHistory deletes the revisions of env older than the latest keep, so
// storage and the time to read an environment stop growing with its history.
// Only a workspace admin may compact, on a backend that can delete.
//
// The revision keep-1 steps behind the current one (following each revision's
// first parent) becomes the floor: it and every revision descending from it
// stay. Everything else is deleted, after a record listing it is published and
// a Control puts that record in force, so other devices accept that those
// revisions are gone instead of reporting a rollback. The environment must have one head; concurrent heads
// are merged with sync first.
func (a *App) CompactHistory(ctx context.Context, env string, keep int) (result *CompactResult, err error) {
	defer apperr.NormalizeInto(&err)
	if keep < 1 {
		return nil, apperr.New(apperr.CodeInvalidArgument, "keep at least one revision", nil)
	}
	s, err := a.openPurgeSession(ctx)
	if err != nil {
		return nil, err
	}
	defer s.Close()
	if err := s.loadEnvironments(ctx); err != nil {
		return nil, err
	}
	// Before saying whether the name exists: a missing one stands for a
	// resource nobody holds a role on.
	if err := s.mayDelete(s.resource(env)); err != nil {
		return nil, err
	}
	resolved, err := resolveEnvironment(s.cfg, env)
	if err != nil {
		return nil, err
	}
	return s.compactResource(ctx, s.resource(resolved.Name), keep)
}

// compactResource is CompactHistory for one storage resource.
func (s *session) compactResource(ctx context.Context, resource string, keep int) (result *CompactResult, err error) {
	if err := s.mayDelete(resource); err != nil {
		return nil, err
	}
	read, err := s.readResource(ctx, resource, nil, true)
	if IsNotFoundError(err) {
		return &CompactResult{}, nil
	}
	if err != nil {
		return nil, err
	}
	if err := conflictError(read.conflicts); err != nil {
		return nil, err
	}
	if len(read.heads) != 1 {
		return nil, apperr.New(apperr.CodeConflict, "the environment has concurrent changes; run 'enbu sync' to merge them, then compact", nil)
	}
	sv := read.view
	head := read.heads[0].Digest
	floor := compactionFloor(sv, head, keep)
	kept := keptRevisions(sv.Graph, head, floor)
	var removed []digest.Digest
	for d := range sv.States {
		if !kept[d] {
			removed = append(removed, d)
		}
	}
	slices.Sort(removed)
	scope := storage.StateScope(s.workspace, resource)
	result = &CompactResult{Kept: len(kept)}
	// Publish the records and the Control listing them before deleting
	// anything: a device must never see a revision it accepted gone without
	// the record that excuses it.
	var replaced []digest.Digest
	if len(removed) > 0 {
		if !storage.CanDelete(s.store) {
			return nil, apperr.New(apperr.CodeInvalidArgument, "this storage cannot delete stored revisions", nil)
		}
		var list []digest.Digest
		if list, replaced, err = s.consolidate(ctx, resource, sv.Graph, kept, removed); err != nil {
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
	}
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
	if len(removed)+len(junk) == 0 {
		return result, nil
	}
	if !storage.CanDelete(s.store) {
		return nil, apperr.New(apperr.CodeInvalidArgument, "this storage cannot delete stored revisions", nil)
	}
	for _, d := range append(removed, junk...) {
		if err := s.store.Delete(ctx, storage.KindState, scope, d); err != nil && !errorsIsNotFound(err) {
			return result, fmt.Errorf("deleting revision %s after %d deleted: %w", d.Encoded(), result.Removed, storageError(err))
		}
		result.Removed++
	}
	// What the records it replaces excused, its own records excuse now.
	if err := s.deleteCompactions(ctx, scope, replaced); err != nil {
		return result, err
	}
	return result, nil
}

// consolidate reads the records of resource in force and returns what this
// compaction lists in their place and which of them it replaces
// (wsp.Consolidate). It refuses a compaction that would leave more than
// Limits.Compactions records in the Control.
func (s *session) consolidate(ctx context.Context, resource string, g *wsp.Graph, kept map[digest.Digest]bool, removed []digest.Digest) (list, replaced []digest.Digest, err error) {
	records, err := wsp.LoadCompactions(ctx, s.store, s.head, s.workspace, resource)
	if err != nil {
		return nil, nil, wspError(err)
	}
	list, replaced = wsp.Consolidate(records, g, kept, removed)
	if left := len(s.head.CompactionRecords(resource)) - len(replaced) + wsp.RecordsFor(len(list)); left > s.app.Limits.compactions() {
		return nil, nil, apperr.New(apperr.CodeInvalidArgument,
			fmt.Sprintf("compacting would leave %d compaction records, more than the %d a compaction may leave", left, s.app.Limits.compactions()), nil)
	}
	return list, replaced, nil
}

// registerCompaction publishes the Control that puts the published records of
// resource in force in place of the replaced ones. Only the records the
// Control head lists excuse anything, so nothing is deleted before this
// Control is accepted. A concurrent Control change forks the DAG: the
// compaction then stops, and the next operation of an admin of every head
// joins them, keeping these records (wsp.MergeCompactions).
func (s *session) registerCompaction(ctx context.Context, resource string, replaced, published []digest.Digest) error {
	current := s.head.CompactionRecords(resource)
	records := slices.DeleteFunc(slices.Clone(current), func(d digest.Digest) bool { return slices.Contains(replaced, d) })
	records = append(records, published...)
	slices.Sort(records)
	records = slices.Compact(records)
	if slices.Equal(records, current) {
		return nil // a compaction run again after it registered these records
	}
	return s.setCompactions(ctx, resource, records, "compacting")
}

// setCompactions publishes a Control listing records for resource and accepts it.
func (s *session) setCompactions(ctx context.Context, resource string, records []digest.Digest, doing string) error {
	v, err := wsp.UpdateControl(ctx, s.store, s.view, s.signer, func(c *wsp.Control) error {
		*c = c.WithEnv(resource)
		c.SetCompactionRecords(resource, records)
		return nil
	})
	if _, ok := errors.AsType[*wsp.ForkError](err); ok {
		return apperr.Wrap(apperr.CodeConflict, fmt.Sprintf("the workspace control changed while %s; run it again", doing), err, nil)
	}
	if err != nil {
		return wspError(err)
	}
	if err := s.app.acceptControlHead(ctx, v); err != nil {
		return err
	}
	// A concurrent change may have joined this Control into one that lists
	// other records, such as a fork resolution discarding it because its
	// author was removed. Nothing may be deleted on records out of force.
	view, err := s.app.Limits.Protocol.LoadControl(ctx, s.store, s.workspace, digest.Digest(s.cfg.ControlGenesis), []digest.Digest{v.Digest})
	if err != nil {
		return wspError(err)
	}
	if view.Forked() || !slices.Equal(view.Heads[0].CompactionRecords(resource), v.CompactionRecords(resource)) {
		return apperr.New(apperr.CodeConflict, fmt.Sprintf("the workspace control changed while %s; run it again", doing), nil)
	}
	return nil
}

// compactions returns the records of resource in force: those the newest
// Control head lists. It reads the Control again, since an admin may have
// compacted since this session read it. While that Control is forked, the
// session's own head decides.
func (s *session) compactions(ctx context.Context, resource string) ([]*wsp.VerifiedCompaction, error) {
	cp, err := s.cps.Control()
	if err != nil {
		return nil, err
	}
	for _, h := range s.view.Heads {
		cp = append(cp, h.Digest)
	}
	view, err := s.app.Limits.Protocol.LoadControl(ctx, s.store, s.workspace, digest.Digest(s.cfg.ControlGenesis), cp)
	if err != nil {
		return nil, wspError(err)
	}
	head := s.head
	if !view.Forked() {
		head = view.Heads[0]
	}
	if head == nil {
		return nil, wspError(&wsp.ForkError{Heads: view.Heads})
	}
	records, err := wsp.LoadCompactions(ctx, s.store, head, s.workspace, resource)
	if err != nil {
		return nil, wspError(err)
	}
	return records, nil
}

// deleteCompactions deletes records that this compaction's records replace.
func (s *session) deleteCompactions(ctx context.Context, scope string, records []digest.Digest) error {
	for _, d := range records {
		if err := s.store.Delete(ctx, storage.KindCompaction, scope, d); err != nil && !errorsIsNotFound(err) {
			return fmt.Errorf("deleting the replaced compaction record %s: %w", d.Encoded(), storageError(err))
		}
	}
	return nil
}

// keptRevisions returns the ancestors of head that descend from floor, floor
// and head included.
func keptRevisions(g *wsp.Graph, head, floor digest.Digest) map[digest.Digest]bool {
	anc := g.Ancestors(head)
	children := map[digest.Digest][]digest.Digest{}
	for d := range anc {
		for _, p := range g.Parents(d) {
			if anc[p] {
				children[p] = append(children[p], d)
			}
		}
	}
	kept := map[digest.Digest]bool{floor: true}
	stack := []digest.Digest{floor}
	for len(stack) > 0 {
		cur := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		for _, c := range children[cur] {
			if !kept[c] {
				kept[c] = true
				stack = append(stack, c)
			}
		}
	}
	return kept
}

// judge verifies a listed revision that the read did not hold. bad reports
// one storage serves but that fails verification, so deleting it loses
// nothing. A revision that could not be fetched may only be unreachable for
// now and is left alone. One that verifies (returned) may have been published
// after the read, under the Control this session read or a newer one. One
// naming a Control that storage does not show returns
// wsp.ErrUnknownStateControl, because it cannot be judged.
func (s *session) judge(ctx context.Context, resource, scope string, rev digest.Digest) (*wsp.VerifiedState, bool, error) {
	head, err := s.store.FetchHead(ctx, storage.KindState, scope, rev)
	switch {
	case errors.Is(err, storage.ErrNotFound), errors.Is(err, storage.ErrCorrupt):
		return nil, false, nil
	case err != nil:
		return nil, false, storageError(err)
	}
	st, err := wsp.VerifyRevision(s.view, s.workspace, resource, rev, head)
	if errors.Is(err, wsp.ErrUnknownStateControl) {
		// Members changed since this session read the Control.
		view, lerr := s.app.Limits.Protocol.LoadControl(ctx, s.store, s.workspace, digest.Digest(s.cfg.ControlGenesis), nil)
		if lerr != nil {
			return nil, false, wspError(lerr)
		}
		st, err = wsp.VerifyRevision(view, s.workspace, resource, rev, head)
	}
	if errors.Is(err, wsp.ErrUnknownStateControl) {
		return nil, false, err
	}
	return st, errors.Is(err, wsp.ErrInvalid), nil
}

// compactionFloor walks keep-1 steps back from head along first parents. A
// history shorter than that ends at its first revision.
func compactionFloor(sv *wsp.StateView, head digest.Digest, keep int) digest.Digest {
	floor := head
	for i := 1; i < keep; i++ {
		next := digest.Digest("")
		for _, p := range sv.Graph.Parents(floor) {
			if sv.Graph.Has(p) {
				next = p
				break
			}
		}
		if next == "" {
			break
		}
		floor = next
	}
	return floor
}

// publishCompaction publishes the records of one compaction, as many as the
// removed list needs.
func (s *session) publishCompaction(ctx context.Context, resource string, floor digest.Digest, removed []digest.Digest) ([]digest.Digest, error) {
	if len(removed) == 0 {
		return nil, nil
	}
	var published []digest.Digest
	slices.Sort(removed)
	for start := 0; start < len(removed); start += wsp.MaxCompactionRemoved {
		end := min(start+wsp.MaxCompactionRemoved, len(removed))
		c := wsp.Compaction{Workspace: s.workspace, Resource: resource, Floor: floor, Removed: removed[start:end]}
		blob, err := wsp.EncodeCompaction(c)
		if err != nil {
			return nil, err
		}
		rev := digest.FromBytes(blob)
		obj := storage.Object{Kind: storage.KindCompaction, Scope: c.Scope(), Rev: rev, Head: blob}
		if err := s.store.Publish(ctx, obj); err != nil {
			return nil, fmt.Errorf("saving the compaction record: %w", storageError(err))
		}
		published = append(published, rev)
	}
	return published, nil
}
