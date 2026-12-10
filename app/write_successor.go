package app

import (
	"context"
	"maps"
	"slices"

	"github.com/enbu-net/enbu/pkg/apperr"
	"github.com/enbu-net/enbu/pkg/environment"
	"github.com/enbu-net/enbu/pkg/merge"
	"github.com/enbu-net/enbu/pkg/wsp"
	"github.com/opencontainers/go-digest"
)

// carriedChange is a change a write published in a workspace an admin then
// founded again: the content it read and the content it published there.
type carriedChange struct {
	base, mine environment.Content
}

// in reports whether content already holds the change, as when whoever
// followed first carried it with the rest.
func (c *carriedChange) in(content environment.Content) bool {
	if c == nil {
		return false
	}
	// By variable, as readers merge: a file rewritten by a merge may quote
	// its values otherwise.
	values := func(m environment.Content) map[string]string {
		out := environment.Explode(m)
		maps.DeleteFunc(out, func(k, _ string) bool { return environment.IsLayout(k) })
		return out
	}
	now := values(content)
	merged, conflicts := merge.Merge([]map[string]string{values(c.base)}, []map[string]string{now, values(c.mine)}, nil)
	return len(conflicts) == 0 && maps.Equal(merged, now)
}

// moveWrite goes on with a write whose revision landed in the old workspace
// after an admin founded it again: whoever carried the content there may have
// read it before the revision landed, and nobody reads the old workspace any
// more. The session already followed; the next attempt writes the change
// again there, unless the content carried holds it.
func (w *write) moveWrite(st *wsp.VerifiedState, last bool) ([]digest.Digest, bool, error) {
	if st != nil {
		w.carried = &carriedChange{base: w.base, mine: w.content}
	}
	w.published, w.stranded = nil, map[digest.Digest]bool{}
	if last {
		return nil, false, apperr.New(apperr.CodeConflict, "the workspace was founded again while saving; try again", nil)
	}
	return nil, true, nil
}

// carriedIn reports whether cur already holds the change this call
// published in the old workspace: in its content, or, when cur has
// conflicts, as one of the ways to settle them (a conflict the change took
// part in moved with it).
func (w *write) carriedIn(ctx context.Context, cur *resourceRead) bool {
	if w.carried == nil {
		return false
	}
	if len(cur.conflicts) == 0 {
		return w.carried.in(cur.content)
	}
	_, variants, err := w.s.conflictVariants(ctx, w.req.resource, cur.conflicts)
	return err == nil && slices.ContainsFunc(variants, w.carried.in)
}
