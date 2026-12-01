package app

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"

	"github.com/enbu-net/enbu/pkg/apperr"
	"github.com/enbu-net/enbu/pkg/merge"
	"github.com/enbu-net/enbu/pkg/wsp"
	"github.com/opencontainers/go-digest"
)

const maxRetries = 3

func (a *App) changeSecret(ctx context.Context, env, op string, change func(map[string]string) error) error {
	return a.changeSecretWith(ctx, env, op, nil, nil, change)
}

// changeSecretAt is changeSecret that, given expected, first checks that env is
// still the environment the caller showed and keeps writing to it on a retry.
func (a *App) changeSecretAt(ctx context.Context, env string, expected *EnvironmentTarget, op string, change func(map[string]string) error) error {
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
func (a *App) changeSecretWith(ctx context.Context, env, op string, choices map[string]merge.Choice, seen []string, change func(map[string]string) error) error {
	s, resolved, err := a.openEnvironment(ctx, env)
	if err != nil {
		return err
	}
	return a.changeResource(ctx, s, a.openSession, s.resource(resolved.Name), op, choices, seen, nil, change)
}

// changeResource is changeSecretWith for one storage resource. It takes over s
// and closes it.
func (a *App) changeResource(ctx context.Context, s *session, reopen func(context.Context) (*session, error), resource, op string, choices map[string]merge.Choice, seen []string, check func(*session, *wsp.StateView) error, change func(map[string]string) error) error {
	_, err := a.changeResourceHeads(ctx, s, reopen, resource, op, choices, seen, check, change)
	return err
}

// changeResourceHeads is changeResource that also returns the revisions that
// hold the result: the one it published, or the heads it found holding it
// already.
func (a *App) changeResourceHeads(ctx context.Context, s *session, reopen func(context.Context) (*session, error), resource, op string, choices map[string]merge.Choice, seen []string, check func(*session, *wsp.StateView) error, change func(map[string]string) error) ([]digest.Digest, error) {
	defer func() { // s is replaced when the member list changes
		if s != nil {
			s.Close()
		}
	}()
	attempts := maxRetries
	if op == "sync" {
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
		a.emitStepProgress(op, "pull_secrets", "start")
		var checkView func(*wsp.StateView) error
		if check != nil {
			checkView = func(view *wsp.StateView) error { return check(s, view) }
		}
		cur, err := s.readResourceChecked(ctx, resource, choices, true, checkView, published...)
		var secrets map[string]string
		var parents []digest.Digest
		if err != nil {
			if !IsNotFoundError(err) {
				return nil, fmt.Errorf("pulling secrets: %w", err)
			}
			if op == "sync" || op == "delete" {
				a.emitStepProgress(op, "pull_secrets", "done")
				return nil, nil
			}
			if op == "edit" || op == "resolve" {
				return nil, err
			}
			secrets = map[string]string{}
		} else {
			if seen != nil && !slices.Equal(headNames(cur.parents()), seen) {
				return nil, apperr.New(apperr.CodeConflict, "the conflicts changed since you looked at them; run 'enbu resolve' again to see the new values", nil)
			}
			if err := conflictError(cur.conflicts); err != nil {
				// A revision this call published is already merged: the
				// change committed, and it forked like any write that
				// overlapped another. Readers see it among the heads, so
				// reporting a failure would hide a change that took effect.
				// A member change may have restarted this call after the
				// publish: the key must still be the current readers'.
				if publishedInRead(cur, published) {
					if _, err := s.ensureKeys(ctx, resource); err != nil {
						return nil, err
					}
					return published, nil
				}
				return nil, err
			}
			secrets, parents = maps.Clone(cur.secrets), cur.parents()
		}
		// A membership change after Publish may restart this call. If one
		// of our revisions is already in the trusted result, its mutation has
		// committed; applying it again would turn a successful add into a
		// duplicate error or overwrite a later writer's work.
		keysOnly := false
		if !publishedInRead(cur, published) {
			if err := change(secrets); err != nil {
				// A change that changes nothing still publishes to merge
				// several heads or to take over a head no current writer
				// signed, and replaces a key wrapped for other readers than
				// the policy's, so every write brings the environment up to
				// date.
				// Only a writer merges heads or takes one over: readers set
				// aside a revision its author may not write. A reader that
				// may not write replaces the key and leaves the rest to the
				// next writer.
				readOnly := false
				if errors.Is(err, errNoChange) && op == "sync" && cur != nil {
					ok, werr := s.mayWrite(resource)
					if werr != nil {
						return nil, werr
					}
					readOnly = !ok
				}
				if errors.Is(err, errNoChange) && (readOnly || len(parents) <= 1 && (cur == nil || s.headCurrent(cur.heads[0]))) {
					if cur == nil {
						a.emitStepProgress(op, "pull_secrets", "done")
						return parents, nil
					}
					// The data stays; only the key may need replacing,
					// after the same last look as a publish.
					keysOnly = true
				} else if !errors.Is(err, errNoChange) {
					return nil, err
				}
			}
		}
		// Look once more just before publishing: heads that appeared during the
		// edit are merged now, in the same revision.
		var latest *wsp.StateView
		if cur != nil {
			latest, err = s.loadResourceWith(ctx, resource, checkView != nil, published...)
			if latest != nil && checkView != nil {
				if checkErr := checkView(latest); checkErr != nil {
					return nil, checkErr
				}
			}
			if err != nil {
				return nil, err
			}
			if !sameHeads(s.trustedHeads(latest), cur.heads) {
				a.emitRetry(attempt+1, attempts)
				continue
			}
		}
		if keysOnly {
			if _, err := s.ensureKeys(ctx, resource); err != nil {
				return nil, err
			}
			a.emitStepProgress(op, "pull_secrets", "done")
			return parents, nil
		}
		if latest != nil {
			// The change written again after a compaction stranded an
			// earlier attempt replaces that attempt in the same revision, so
			// no reader merges the stranded one without its merge base.
			parents = append(parents, strandedHeads(latest, stranded)...)
		}
		a.emitStepProgress(op, "encrypt", "start")
		a.emitStepProgress(op, "push", "start")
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
			if st != nil && !s.headCurrent(st) {
				// The change took this device's right to write away. The
				// revision took effect if readers keep it: the change
				// vouched for it, or a writer built on it in time.
				// Otherwise every reader sets it aside.
				kept, err := s.revisionKept(ctx, resource, st.Digest)
				if err != nil {
					return nil, err
				}
				if kept {
					return published, nil
				}
				return nil, apperr.New(apperr.CodeAccessDenied, "you may no longer change this environment; the change was set aside", nil)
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
		a.emitStepProgress(op, "push", "done")
		return []digest.Digest{st.Digest}, nil
	}
	return nil, apperr.New(apperr.CodeConflict, fmt.Sprintf("secrets changed by other users while saving; failed after %d attempts", attempts), nil)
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

// revisionKept reports whether a head readers trust in resource is rev or
// descends from it.
func (s *session) revisionKept(ctx context.Context, resource string, rev digest.Digest) (bool, error) {
	sv, err := s.loadResource(ctx, resource)
	if err != nil {
		return false, err
	}
	for _, h := range s.trustedHeads(sv) {
		if h.Digest == rev || sv.Graph.Ancestors(h.Digest)[rev] {
			return true, nil
		}
	}
	return false, nil
}
