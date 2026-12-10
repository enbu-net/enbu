package app

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"

	"github.com/enbu-net/enbu/pkg/apperr"
	"github.com/enbu-net/enbu/pkg/environment"
	"github.com/enbu-net/enbu/pkg/protocol"
	"github.com/enbu-net/enbu/pkg/wsp"
	"github.com/opencontainers/go-digest"
)

// write is one changeResource call: its session, which a member change
// replaces, and what its attempts published.
type write struct {
	app    *App
	s      *session
	reopen func(context.Context) (*session, error)
	req    writeRequest
	// published are the revisions this call made; a stale listing may not
	// show them yet.
	published []digest.Digest
	// stranded are those a compaction may have cut off from their history;
	// the call writes their change again (withdrawStranded).
	stranded map[digest.Digest]bool
	// carried is a change this call published in the workspace an admin
	// then founded again, which it writes again there (moveWrite).
	carried *carriedChange
	// base and content are what the latest attempt read and published.
	base, content environment.Content
}

func (w *write) close(ctx context.Context) {
	if w.s == nil {
		return
	}
	if len(w.stranded) > 0 {
		w.s.withdrawStranded(ctx, w.req.resource, w.stranded)
	}
	w.s.Close()
}

func (w *write) progress(step Step, status StepStatus) {
	w.app.emitStepProgress(w.req.op, step, status)
}

func (w *write) checkView() func(*wsp.StateView) error {
	if w.req.check == nil {
		return nil
	}
	s := w.s
	return func(view *wsp.StateView) error { return w.req.check(s, view) }
}

// attempt reads, changes and publishes once. protocol.DecideRead and
// protocol.DecideChange decide what it does; again asks for another attempt.
func (w *write) attempt(ctx context.Context, last bool) (heads []digest.Digest, again bool, err error) {
	w.progress(StepFetch, StepStart)
	if w.req.op != OpSync {
		// A sync changes no content, only the keys, so it does not stay
		// behind.
		if err := w.s.refuseWhileFounding(); err != nil {
			return nil, false, err
		}
	}
	r, err := w.read(ctx)
	if err != nil {
		return nil, false, err
	}
	cur, read := r.cur, r.input
	if done, heads, err := w.decideRead(ctx, r); done {
		return heads, false, err
	}
	content, parents, step, err := w.apply(cur, read)
	if err != nil {
		return nil, false, err
	}
	if step == protocol.ChangeNothing {
		w.progress(StepFetch, StepDone)
		return parents, false, nil
	}
	// Look once more just before publishing: heads that appeared during the
	// edit are merged now, in the same revision.
	latest, moved, err := w.recheck(ctx, cur)
	if err != nil || moved {
		return nil, moved, err
	}
	if step == protocol.ChangeKeysOnly {
		if _, err := w.s.ensureKeys(ctx, w.req.resource); err != nil {
			return nil, false, err
		}
		w.progress(StepFetch, StepDone)
		return parents, false, nil
	}
	if latest != nil {
		// The change written again after a compaction stranded an earlier
		// attempt replaces that attempt in the same revision, so no reader
		// merges the stranded one without its merge base.
		parents = append(parents, strandedHeads(latest, w.stranded)...)
	}
	w.base, w.content = environment.Content{}, content
	if cur != nil {
		w.base = cur.content
	}
	return w.publish(ctx, content, parents, last)
}

// writeRead is what an attempt read: the merged content, nil with the
// not-found error in missing when the resource has no trusted revision, and
// what protocol.DecideRead needs of it.
type writeRead struct {
	cur     *resourceRead
	missing error
	input   protocol.ReadInput
}

func (w *write) read(ctx context.Context) (writeRead, error) {
	cur, err := w.s.readResourceWith(ctx, w.req.resource, readOptions{
		choices: w.req.choices, record: true, check: w.checkView(), also: w.published, stranded: w.stranded,
	})
	r := writeRead{input: protocol.ReadInput{OnMissing: w.req.op.onMissing()}}
	if IsNotFoundError(err) {
		r.missing = err
		return r, nil
	}
	if err != nil {
		return writeRead{}, fmt.Errorf("reading the environment: %w", err)
	}
	if cur.content.Deleted() && w.req.op != OpRemove && w.req.op != OpSync && !publishedInRead(cur, w.published) {
		// A deletion landed after the caller found the environment by its
		// name: the name stands for nothing now, so nothing is written into
		// the tombstone (which a purge cleared).
		name := cur.content.Name()
		return writeRead{}, environmentMissing(name)
	}
	r.cur, r.input.Found = cur, true
	r.input.Stale = w.req.seen != nil && !slices.Equal(headNames(cur.parents()), w.req.seen)
	r.input.Conflicted = len(cur.conflicts) > 0
	r.input.Overwrites = w.req.overwrite
	r.input.Committed = publishedInRead(cur, w.published) || w.carriedIn(ctx, cur)
	return r, nil
}

// decideRead carries out protocol.DecideRead; done ends the call.
func (w *write) decideRead(ctx context.Context, r writeRead) (done bool, heads []digest.Digest, err error) {
	switch protocol.DecideRead(r.input) {
	case protocol.ReadSkip:
		w.progress(StepFetch, StepDone)
		return true, nil, nil
	case protocol.ReadMissing:
		return true, nil, r.missing
	case protocol.ReadStale:
		return true, nil, apperr.New(apperr.CodeConflict, "the conflicts changed since you looked at them; run 'enbu resolve' again to see the new values", nil)
	case protocol.ReadConflict:
		return true, nil, conflictError(r.cur.conflicts)
	case protocol.ReadCommitted:
		// A member change may have restarted this call after the publish:
		// the key must still be the current readers'.
		if _, err := w.s.ensureKeys(ctx, w.req.resource); err != nil {
			return true, nil, err
		}
		if len(w.published) == 0 {
			// Carried here by whoever followed first (moveWrite).
			return true, r.cur.parents(), nil
		}
		return true, w.published, nil
	case protocol.ReadChange:
	}
	return false, nil, nil
}

// apply applies the change to a copy of the merged content and decides with
// protocol.DecideChange what to publish.
func (w *write) apply(cur *resourceRead, read protocol.ReadInput) (environment.Content, []digest.Digest, protocol.ChangeStep, error) {
	content, parents := environment.Content{}, []digest.Digest(nil)
	if cur != nil {
		content, parents = maps.Clone(cur.content), cur.parents()
	}
	// A membership change after Publish may restart this call. If one of our
	// revisions is already in the trusted result, its mutation has committed;
	// applying it again would turn a successful add into a duplicate error or
	// overwrite a later writer's work.
	next := protocol.ChangeInput{Found: cur != nil, Committed: read.Committed, Heads: len(parents), Sync: w.req.op == OpSync, MayWrite: true}
	if !read.Committed {
		err := w.req.change(content)
		if err != nil && !errors.Is(err, errNoChange) {
			return nil, nil, 0, err
		}
		next.Changed = err == nil
	}
	if cur != nil && !next.Changed && !next.Committed {
		var err error
		if next.HeadCurrent, err = w.s.headCurrent(cur.heads[0]); err != nil {
			return nil, nil, 0, err
		}
		if next.Sync {
			if next.MayWrite, err = w.s.mayWrite(w.req.resource); err != nil {
				return nil, nil, 0, err
			}
		}
	}
	return content, parents, protocol.DecideChange(next), nil
}

// recheck loads the resource again; moved reports heads that changed since
// cur, which the next attempt merges.
func (w *write) recheck(ctx context.Context, cur *resourceRead) (latest *wsp.StateView, moved bool, err error) {
	if cur == nil {
		return nil, false, nil
	}
	check := w.checkView()
	latest, err = w.s.loadResourceWith(ctx, w.req.resource, check != nil, w.published...)
	if latest != nil && check != nil {
		if checkErr := check(latest); checkErr != nil {
			return nil, false, checkErr
		}
	}
	if err != nil {
		return nil, false, err
	}
	heads, err := w.s.trustedHeadsExcept(latest, w.stranded)
	if err != nil {
		return nil, false, err
	}
	return latest, !sameHeads(heads, cur.heads), nil
}

// publish writes content as a revision on parents and classifies the result.
func (w *write) publish(ctx context.Context, content environment.Content, parents []digest.Digest, last bool) ([]digest.Digest, bool, error) {
	w.progress(StepEncrypt, StepStart)
	w.progress(StepPush, StepStart)
	st, err := w.s.writeState(ctx, w.req.resource, content, parents)
	if st != nil {
		w.published = append(w.published, st.Digest)
	}
	if errors.Is(err, errControlMoved) {
		return w.controlMoved(ctx, st, last)
	}
	if err != nil {
		return nil, false, fmt.Errorf("saving the encrypted revision: %w", err)
	}
	if err := w.s.acceptPublished(ctx, w.req.resource, st, w.stranded); errors.Is(err, errStranded) {
		// A compaction may be deleting the history st was built on. Write
		// the change again on what it keeps; withdrawStranded then
		// replaces st.
		w.stranded[st.Digest] = true
		return nil, true, nil
	} else if err != nil {
		return nil, false, err
	}
	w.progress(StepPush, StepDone)
	return []digest.Digest{st.Digest}, false, nil
}

// controlMoved handles a publish that found the member list changed: the call
// starts over on the new one so removed members are not encrypted for. A
// revision st already published stays and is merged by the next read, so a
// last attempt that gives up reports it when readers keep it.
func (w *write) controlMoved(ctx context.Context, st *wsp.VerifiedState, last bool) ([]digest.Digest, bool, error) {
	genesis, from := w.s.cfg.ControlGenesis, w.s.cfg.Storage
	w.s.Close()
	s, err := w.reopen(ctx)
	w.s = s
	if err == nil && s.cfg.ControlGenesis != genesis {
		return w.moveWrite(st, last)
	}
	if err != nil {
		// What this write published, on this attempt or an earlier one, is
		// stored under the Control it was written for, and readers merge
		// it. A fork of the new Control, which only an admin joins, does
		// not undo it.
		// A revision set aside as stranded counts for nothing.
		kept := slices.DeleteFunc(slices.Clone(w.published), func(d digest.Digest) bool { return w.stranded[d] })
		if apperr.Is(err, apperr.CodeControlForked) && len(kept) > 0 {
			if err := movedInFork(err, genesis, from); err != nil {
				return nil, false, err
			}
			return kept, false, nil
		}
		return nil, false, err
	}
	current := true
	if st != nil {
		if current, err = s.headCurrent(st); err != nil {
			return nil, false, err
		}
	}
	if !current {
		// The change took this device's right to write away. The revision
		// took effect if readers keep it: the change vouched for it, or a
		// writer built on it in time. Otherwise every reader sets it aside.
		kept, err := s.revisionKept(ctx, w.req.resource, st.Digest)
		if err != nil {
			return nil, false, err
		}
		if kept {
			return w.published, false, nil
		}
		return nil, false, apperr.New(apperr.CodeAccessDenied, "you may no longer change this environment; the change was set aside", nil)
	}
	if last {
		heads, err := w.giveUp(ctx, apperr.Wrap(apperr.CodeConflict, "workspace members kept changing while saving; try again", errControlMoved, nil))
		return heads, false, err
	}
	return nil, true, nil
}

// compactedMeanwhile reports whether err is a rollback that a Control
// published since the session opened may excuse, such as a purge deleting
// the revisions this write had just read, and if so reopens the session on
// that Control for the next attempt. A rollback no Control explains stays
// one: the next attempt finds it again.
func (w *write) compactedMeanwhile(ctx context.Context, err error) bool {
	if !apperr.Is(err, apperr.CodeRollback) || w.s == nil || !w.s.controlAdvanced(ctx) {
		return false
	}
	s, rerr := w.reopen(ctx)
	if rerr != nil {
		// Keep the session: close still withdraws what this call stranded.
		return false
	}
	w.s.Close()
	w.s = s
	return true
}

// movedInFork is storage_moved when a head of the fork err reports moves the
// workspace on: names a successor (errFounding: the founder may have carried
// before the revision landed, and nobody reads the old workspace once the
// fork is joined, refuseWhileFounding), or other storage than the write
// published to (the migration may have copied before the revision landed,
// and devices already there do not see it until an admin joins the fork and
// follows). The revision stays where it is, so the write may still take
// effect.
func movedInFork(err error, genesis, storageURL string) error {
	f, ok := errors.AsType[*wsp.ForkError](err)
	if !ok {
		return nil
	}
	if named := unfollowedSuccessor(f.Heads, genesis); named != nil {
		return errFounding(named)
	}
	for _, h := range f.Heads {
		if h.Storage != "" && h.Storage != storageURL {
			return apperr.New(apperr.CodeStorageMoved, "the workspace moved to other storage while saving; an admin must resolve the fork it raced", apperr.Params{paramStorage: h.Storage})
		}
	}
	return nil
}
