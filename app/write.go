package app

import (
	"context"
	"fmt"
	"maps"
	"slices"

	"github.com/enbu-net/enbu/pkg/apperr"
	"github.com/enbu-net/enbu/pkg/environment"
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
	change   func(environment.Content) error
	// overwrite says change replaces everything it is given, so conflicts
	// do not stop it (protocol.ReadInput.Overwrites).
	overwrite bool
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
	for attempt := range attempts {
		heads, again, err := w.attempt(ctx, attempt == attempts-1)
		if err != nil && attempt < attempts-1 && w.compactedMeanwhile(ctx, err) {
			continue
		}
		if err != nil || !again {
			return heads, err
		}
	}
	return w.giveUp(ctx, apperr.New(apperr.CodeConflict, fmt.Sprintf("the environment changed by other users while saving; failed after %d attempts", attempts), nil))
}

// giveUp ends a write whose attempts ran out with failure, a conflict. A
// conflict must mean that nothing this call published counts for readers: it
// withdraws what a compaction stranded now, and when a revision it published
// is still kept (a withdrawal that failed or found nothing to replace, because
// the compaction failed and left its history, or one written for a member
// list that changed since), the change took effect after all.
func (w *write) giveUp(ctx context.Context, failure error) ([]digest.Digest, error) {
	withdrawn := map[digest.Digest]bool{}
	if len(w.stranded) > 0 {
		withdrawn = w.s.withdrawStranded(ctx, w.req.resource, w.stranded)
		w.stranded = map[digest.Digest]bool{}
	}
	var live []digest.Digest
	for _, rev := range w.published {
		if !withdrawn[rev] {
			live = append(live, rev)
		}
	}
	kept, err := w.s.revisionsKept(ctx, w.req.resource, live)
	if err != nil {
		return nil, err
	}
	if len(kept) > 0 {
		return kept, nil
	}
	return nil, failure
}

// onMissing is what op does to a resource with no trusted revision.
func (op Operation) onMissing() protocol.OnMissing {
	switch op {
	case OpSync, OpDelete:
		return protocol.MissingSkip
	case OpResolve:
		return protocol.MissingFail
	default:
		// add, edit (which finds no variable to change), remove, import,
		// push and pull, and the environment's own create, rename and
		// restore, write a first revision.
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
// It returns the revisions it replaced.
func (s *session) withdrawStranded(ctx context.Context, resource string, stranded map[digest.Digest]bool) map[digest.Digest]bool {
	cur, err := s.readResourceWith(ctx, resource, readOptions{also: slices.Collect(maps.Keys(stranded)), stranded: stranded})
	if err != nil {
		return nil
	}
	replaced := strandedHeads(cur.view, stranded)
	if len(replaced) == 0 {
		return nil
	}
	content, parents, ok := s.withdrawalBase(ctx, cur)
	if !ok {
		return nil
	}
	st, err := s.writeState(ctx, resource, content, append(parents, replaced...))
	if err != nil || s.acceptPublished(ctx, resource, st, stranded) != nil {
		return nil
	}
	out := map[digest.Digest]bool{}
	for _, rev := range replaced {
		out[rev] = true
	}
	return out
}

// withdrawalBase is what a withdrawal writes and builds on: the merge of the
// kept heads, or, when they conflict among themselves, one of them as it is,
// which leaves them conflicting exactly as before. That head's history must be
// there: one cut off from it may be another writer's stranded revision, which
// that writer withdraws only while it is still a head.
func (s *session) withdrawalBase(ctx context.Context, cur *resourceRead) (environment.Content, []digest.Digest, bool) {
	if len(cur.conflicts) == 0 {
		return cur.content, cur.parents(), true
	}
	i := slices.IndexFunc(cur.heads, func(h *wsp.VerifiedState) bool { return parentsPresent(cur.view, h) })
	if i < 0 {
		return nil, nil, false
	}
	content, err := s.decrypt(ctx, cur.heads[i])
	if err != nil {
		return nil, nil, false
	}
	return content, []digest.Digest{cur.heads[i].Digest}, true
}

// revisionKept reports whether a head readers trust in resource is rev or
// descends from it.
func (s *session) revisionKept(ctx context.Context, resource string, rev digest.Digest) (bool, error) {
	kept, err := s.revisionsKept(ctx, resource, []digest.Digest{rev})
	return len(kept) > 0, err
}

// revisionsKept are the revisions of revs that a head readers trust in
// resource is or descends from.
func (s *session) revisionsKept(ctx context.Context, resource string, revs []digest.Digest) ([]digest.Digest, error) {
	if len(revs) == 0 {
		return nil, nil
	}
	sv, err := s.loadResource(ctx, resource, revs...)
	if err != nil {
		return nil, err
	}
	var kept []digest.Digest
	heads, err := s.trustedHeads(sv)
	if err != nil {
		return nil, err
	}
	for _, rev := range revs {
		if slices.ContainsFunc(heads, func(h *wsp.VerifiedState) bool { return h.Digest == rev || sv.Graph.Ancestors(h.Digest)[rev] }) {
			kept = append(kept, rev)
		}
	}
	return kept, nil
}
