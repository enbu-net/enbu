package app

import (
	"context"
	"fmt"
	"maps"
	"slices"

	"github.com/enbu-net/enbu/pkg/apperr"
	"github.com/enbu-net/enbu/pkg/merge"
	"github.com/enbu-net/enbu/pkg/protocol"
	"github.com/enbu-net/enbu/pkg/wsp"
	"github.com/opencontainers/go-digest"
)

// Env names an environment for a caller that showed no particular one, such
// as the CLI: the write goes to whatever environment has that name now, with
// no screen check. A frontend that shows an environment must pass the full
// EnvironmentTarget it showed and refuse one without a workspace ID (as
// desktop.Service does with requireShown), or a stale screen could write to
// another environment of the same name.
func Env(name string) EnvironmentTarget { return EnvironmentTarget{Environment: name} }

// openTarget opens target's environment. A target with a workspace ID is the
// environment a frontend showed: unless it is still that workspace and
// incarnation, openTarget fails with CodeConflict, and the returned reopen
// keeps this config, so a retry after the environment was deleted and
// re-created elsewhere cannot move the write to the new environment of the
// same name.
func (a *App) openTarget(ctx context.Context, target EnvironmentTarget) (*session, *ResolvedEnvironment, func(context.Context) (*session, error), error) {
	s, resolved, err := a.openEnvironment(ctx, target.Environment)
	if err != nil {
		return nil, nil, nil, err
	}
	if target.WorkspaceID == "" {
		return s, resolved, a.openSession, nil
	}
	if !s.matchesEnvironment(target) {
		s.Close()
		return nil, nil, nil, apperr.New(apperr.CodeConflict, "the environment on screen changed; look at it again", nil)
	}
	cfg := s.cfg
	return s, resolved, func(ctx context.Context) (*session, error) { return a.openSessionWith(ctx, cfg) }, nil
}

// Retry bounds of a write. Each attempt reads, changes and publishes once;
// a sync, which a member change runs for every environment, gets more.
const (
	maxRetries      = 3
	maxSyncAttempts = 5
)

// writeRequest is one change to one storage resource. change edits the
// merged content in place and returns errNoChange when it leaves it alone.
// choices settles conflicts a person decided, against the heads they saw
// (nil when they saw none). check vets every view the write reads.
type writeRequest struct {
	resource string
	op       Operation
	choices  map[string]merge.Choice
	seen     []string
	check    func(*session, *wsp.StateView) error
	change   func(envContent) error
}

// changeEnvironment runs req on target's environment, whose resource it fills in.
// It never overwrites: if another writer published meanwhile, both revisions
// exist and whichever reads next merges them. Before publishing it looks once
// more, so a head that appeared during the edit is merged now rather than left
// for later.
func (a *App) changeEnvironment(ctx context.Context, target EnvironmentTarget, req writeRequest) error {
	s, resolved, reopen, err := a.openTarget(ctx, target)
	if err != nil {
		return err
	}
	req.resource = s.resource(resolved.Name)
	_, err = a.changeResource(ctx, s, reopen, req)
	return err
}

// changeResource reads the merged content of req.resource, applies the
// change, and publishes the result as a new revision whose parents are every
// head it saw. It returns the revisions that hold the result: the one it
// published, or the heads it found holding it already. It takes over s and
// closes it.
func (a *App) changeResource(ctx context.Context, s *session, reopen func(context.Context) (*session, error), req writeRequest) ([]digest.Digest, error) {
	w := &write{app: a, s: s, reopen: reopen, req: req, stranded: map[digest.Digest]bool{}}
	defer w.close(ctx)
	attempts := maxRetries
	if req.op == OpSync {
		attempts = maxSyncAttempts
	} else if err := s.requireWrite(req.resource); err != nil {
		// Say so before reading: the change itself may not apply either.
		return nil, err
	}
	for attempt := 0; attempt < attempts; attempt++ {
		stranded := len(w.stranded)
		heads, again, err := w.attempt(ctx, attempt == attempts-1)
		if err != nil || !again {
			return heads, err
		}
		// A revision a compaction stranded on the last attempt is not
		// contention: it stays in effect for readers while its history is
		// there, so failing would report a change every device may see.
		// Writing it again on what the compaction keeps replaces it.
		if attempt == attempts-1 && len(w.stranded) > stranded && attempts < maxAttemptsWithStranded(w.req.op) {
			attempts++
		}
	}
	return nil, apperr.New(apperr.CodeConflict, fmt.Sprintf("the environment changed by other users while saving; failed after %d attempts", attempts), nil)
}

// strandedAttempts bounds the attempts a write adds for revisions a
// compaction stranded on its last one.
const strandedAttempts = 2

func maxAttemptsWithStranded(op Operation) int {
	if op == OpSync {
		return maxSyncAttempts + strandedAttempts
	}
	return maxRetries + strandedAttempts
}

// onMissing is what op does to a resource with no trusted revision.
func (op Operation) onMissing() protocol.OnMissing {
	switch op {
	case OpSync, OpDelete:
		return protocol.MissingSkip
	case OpEdit, OpResolve:
		return protocol.MissingFail
	default:
		// add, remove, import, push and pull, and the environment's own
		// create, rename and restore, write a first revision.
		return protocol.MissingCreate
	}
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
	cur, err := s.readResourceWith(ctx, resource, readOptions{also: slices.Collect(maps.Keys(stranded)), stranded: stranded})
	if err != nil || len(cur.conflicts) > 0 {
		return
	}
	parents := append(cur.parents(), strandedHeads(cur.view, stranded)...)
	if len(parents) == len(cur.heads) {
		return
	}
	if st, err := s.writeState(ctx, resource, cur.content, parents); err == nil {
		_ = s.acceptPublished(ctx, resource, st, stranded)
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
