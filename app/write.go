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
	"github.com/enbu-net/enbu/pkg/wsp"
	"github.com/opencontainers/go-digest"
)

const maxRetries = 3

func (a *App) changeSecret(ctx context.Context, env string, op writeOp, change func(map[string]string) error) error {
	return a.changeSecretWith(ctx, env, op, nil, nil, change)
}

// changeSecretAt is changeSecret that, given expected, first checks that env is
// still the environment the caller showed and keeps writing to it on a retry.
func (a *App) changeSecretAt(ctx context.Context, env string, expected *EnvironmentTarget, op writeOp, change func(map[string]string) error) error {
	s, resolved, reopen, err := a.openTarget(ctx, env, expected)
	if err != nil {
		return err
	}
	return a.changeResource(ctx, s, reopen, s.resource(resolved.Name), op, nil, nil, nil, change)
}

// openTarget opens env. With expected it fails with CodeConflict unless env is
// that workspace and incarnation, and the returned reopen keeps this config, so
// a retry after the environment was deleted and re-created elsewhere cannot
// move the write to the new environment of the same name.
func (a *App) openTarget(ctx context.Context, env string, expected *EnvironmentTarget) (*session, *ResolvedEnvironment, func(context.Context) (*session, error), error) {
	s, resolved, err := a.openEnvironment(ctx, env)
	if err != nil {
		return nil, nil, nil, err
	}
	if expected == nil {
		return s, resolved, a.openSession, nil
	}
	if !s.matchesEnvironment(*expected) {
		s.Close()
		return nil, nil, nil, apperr.New(apperr.CodeConflict, "the environment on screen changed; look at it again", nil)
	}
	cfg := s.cfg
	return s, resolved, func(ctx context.Context) (*session, error) { return a.openSessionWith(ctx, cfg) }, nil
}

// changeSecretWith reads the merged content, applies change, and publishes the
// result as a new revision whose parents are every head it saw. It never
// overwrites: if another writer published meanwhile, both revisions exist and
// whichever reads next merges them. Before publishing it looks once more, so a
// head that appeared during the edit is merged now rather than left for later.
func (a *App) changeSecretWith(ctx context.Context, env string, op writeOp, choices map[string]merge.Choice, seen []string, change func(map[string]string) error) error {
	s, resolved, err := a.openEnvironment(ctx, env)
	if err != nil {
		return err
	}
	return a.changeResource(ctx, s, a.openSession, s.resource(resolved.Name), op, choices, seen, nil, change)
}

// changeResource is changeSecretWith for one storage resource. It takes over s
// and closes it.
func (a *App) changeResource(ctx context.Context, s *session, reopen func(context.Context) (*session, error), resource string, op writeOp, choices map[string]merge.Choice, seen []string, check func(*session, *wsp.StateView) error, change func(map[string]string) error) error {
	_, err := a.changeResourceHeads(ctx, s, reopen, resource, op, choices, seen, check, change)
	return err
}

// changeResourceHeads is changeResource that also returns the revisions that
// hold the result: the one it published, or the heads it found holding it
// already. protocol.DecideRead and protocol.DecideChange decide each attempt;
// this loop reads, applies the change and publishes.
func (a *App) changeResourceHeads(ctx context.Context, s *session, reopen func(context.Context) (*session, error), resource string, op writeOp, choices map[string]merge.Choice, seen []string, check func(*session, *wsp.StateView) error, change func(map[string]string) error) ([]digest.Digest, error) {
	defer func() { // s is replaced when the member list changes
		if s != nil {
			s.Close()
		}
	}()
	attempts := maxRetries
	if op == opSync {
		attempts = 5
	} else if err := s.requireWrite(resource); err != nil {
		// Say so before reading: the change itself may not apply either.
		return nil, err
	}
	var published []digest.Digest // revisions this call made; a stale listing may not show them yet
	stranded := map[digest.Digest]bool{}
	defer func() { // runs before s is closed
		if s != nil && len(stranded) > 0 {
			s.withdrawStranded(ctx, resource, stranded)
		}
	}()
	for attempt := 0; attempt < attempts; attempt++ {
		s.stranded = stranded
		a.emitStepProgress(op, stepPullSecrets, statusStart)
		var checkView func(*wsp.StateView) error
		if check != nil {
			checkView = func(view *wsp.StateView) error { return check(s, view) }
		}
		cur, err := s.readResourceChecked(ctx, resource, choices, true, checkView, published...)
		if err != nil && !IsNotFoundError(err) {
			return nil, fmt.Errorf("pulling secrets: %w", err)
		}
		found := err == nil
		read := protocol.ReadInput{OnMissing: op.onMissing(), Found: found}
		if found {
			read.Stale = seen != nil && !slices.Equal(headNames(cur.parents()), seen)
			read.Conflicted = len(cur.conflicts) > 0
			read.Committed = publishedInRead(cur, published)
		}
		secrets, parents := map[string]string{}, []digest.Digest(nil)
		switch protocol.DecideRead(read) {
		case protocol.ReadSkip:
			a.emitStepProgress(op, stepPullSecrets, statusDone)
			return nil, nil
		case protocol.ReadMissing:
			return nil, err
		case protocol.ReadStale:
			return nil, apperr.New(apperr.CodeConflict, "the conflicts changed since you looked at them; run 'enbu resolve' again to see the new values", nil)
		case protocol.ReadConflict:
			return nil, conflictError(cur.conflicts)
		case protocol.ReadCommitted:
			// A member change may have restarted this call after the
			// publish: the key must still be the current readers'.
			if _, err := s.ensureKeys(ctx, resource); err != nil {
				return nil, err
			}
			return published, nil
		}
		if found {
			secrets, parents = maps.Clone(cur.secrets), cur.parents()
		}
		// A membership change after Publish may restart this call. If one
		// of our revisions is already in the trusted result, its mutation has
		// committed; applying it again would turn a successful add into a
		// duplicate error or overwrite a later writer's work.
		next := protocol.ChangeInput{Found: found, Committed: read.Committed, Heads: len(parents), Sync: op == opSync, MayWrite: true}
		if !read.Committed {
			err := change(secrets)
			if err != nil && err != errNoChange {
				return nil, err
			}
			next.Changed = err == nil
		}
		if found && !next.Changed && !next.Committed {
			next.HeadCurrent = s.headCurrent(cur.heads[0])
			if next.Sync {
				if next.MayWrite, err = s.mayWrite(resource); err != nil {
					return nil, err
				}
			}
		}
		step := protocol.DecideChange(next)
		if step == protocol.ChangeNothing {
			a.emitStepProgress(op, stepPullSecrets, statusDone)
			return parents, nil
		}
		// Look once more just before publishing: heads that appeared during the
		// edit are merged now, in the same revision.
		var latest *wsp.StateView
		if found {
			latest, err = s.loadResourceWith(ctx, resource, checkView != nil, published...)
			if latest != nil && checkView != nil {
				if checkErr := checkView(latest); checkErr != nil {
					return nil, checkErr
				}
			}
			if err != nil {
				return nil, err
			}
			accepted, err := s.cps.Accepted(resource)
			if err != nil {
				return nil, err
			}
			if !sameHeads(s.trustedHeads(latest, accepted), cur.heads) {
				a.emitRetry(attempt+1, attempts)
				continue
			}
		}
		if step == protocol.ChangeKeysOnly {
			if _, err := s.ensureKeys(ctx, resource); err != nil {
				return nil, err
			}
			a.emitStepProgress(op, stepPullSecrets, statusDone)
			return parents, nil
		}
		if latest != nil {
			// The change written again after a compaction stranded an
			// earlier attempt replaces that attempt in the same revision, so
			// no reader merges the stranded one without its merge base.
			parents = append(parents, strandedHeads(latest, stranded)...)
		}
		a.emitStepProgress(op, stepEncrypt, statusStart)
		a.emitStepProgress(op, stepPush, statusStart)
		st, err := s.writeState(ctx, resource, secrets, parents)
		if st != nil {
			published = append(published, st.Digest)
		}
		if errors.Is(err, errControlMoved) {
			// Members changed while we were working. Start over on the new member
			// list so removed members are not encrypted for; a revision already
			// published stays and is merged by the next read.
			s.Close()
			if s, err = reopen(ctx); err != nil {
				// The revision is stored under the Control it was written
				// for, and readers merge it. A fork of the new Control,
				// which only an admin joins, does not undo it.
				if apperr.Is(err, apperr.CodeControlForked) && st != nil {
					return published, nil
				}
				return nil, err
			}
			if attempt == attempts-1 {
				return nil, apperr.Wrap(apperr.CodeConflict, "workspace members kept changing while saving; try again", errControlMoved, nil)
			}
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("saving encrypted secrets: %w", err)
		}
		if err := s.acceptPublished(ctx, resource, st); errors.Is(err, errStranded) {
			// A compaction may be deleting the history st was built on.
			// Write the change again on what it keeps; withdrawStranded
			// then replaces st.
			stranded[st.Digest] = true
			a.emitRetry(attempt+1, attempts)
			continue
		} else if err != nil {
			return nil, err
		}
		a.emitStepProgress(op, stepPush, statusDone)
		return []digest.Digest{st.Digest}, nil
	}
	return nil, apperr.New(apperr.CodeConflict, fmt.Sprintf("secrets changed by other users while saving; failed after %d attempts", attempts), nil)
}

// onMissing is what op does to a resource with no trusted revision.
func (op writeOp) onMissing() protocol.OnMissing {
	switch op {
	case opSync, opDelete:
		return protocol.MissingSkip
	case opEdit, opResolve:
		return protocol.MissingFail
	}
	return protocol.MissingCreate
}

func publishedInRead(read *resourceRead, published []digest.Digest) bool {
	if read == nil {
		return false
	}
	for _, head := range read.heads {
		ancestors := read.view.Graph.Ancestors(head.Digest)
		for _, revision := range published {
			if ancestors[revision] {
				return true
			}
		}
	}
	return false
}

func sameHeads(a, b []*wsp.VerifiedState) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i].Digest != b[i].Digest {
			return false
		}
	}
	return true
}

// strandedHeads are the heads of sv that are revisions in stranded and that
// trustedHeads set aside: one whose history is still there is a parent already.
func strandedHeads(sv *wsp.StateView, stranded map[digest.Digest]bool) []digest.Digest {
	var out []digest.Digest
	for _, h := range sv.Heads {
		if stranded[h.Digest] && !parentsPresent(sv, h) {
			out = append(out, h.Digest)
		}
	}
	return out
}

// withdrawStranded replaces the revisions of a call that a compaction
// stranded and that are still heads, once the call gave up or wrote its change
// again before it saw them (a stale listing). Left alone, every reader would merge
// one without its merge base, so every value it holds differently from the
// kept heads would come back as a conflict. The replacement merges it in
// without taking anything from it: it keeps the content of the other heads.
// When they conflict there is none to keep, and the stranded revisions stay.
func (s *session) withdrawStranded(ctx context.Context, resource string, stranded map[digest.Digest]bool) {
	s.stranded = stranded
	cur, err := s.readResource(ctx, resource, nil, false, slices.Collect(maps.Keys(stranded))...)
	if err != nil || len(cur.conflicts) > 0 {
		return
	}
	parents := append(cur.parents(), strandedHeads(cur.view, stranded)...)
	if len(parents) == len(cur.heads) {
		return
	}
	if st, err := s.writeState(ctx, resource, cur.secrets, parents); err == nil {
		_ = s.acceptPublished(ctx, resource, st)
	}
}
