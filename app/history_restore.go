package app

import (
	"context"
	"fmt"
	"maps"
	"sort"
	"strconv"

	"github.com/enbu-net/enbu/pkg/apperr"
	"github.com/enbu-net/enbu/pkg/environment"
	"github.com/opencontainers/go-digest"
)

func (a *App) DiffHistory(ctx context.Context, env string, fromIdx, toIdx int) (diff *Diff, err error) {
	defer apperr.NormalizeInto(&err)
	h, err := a.openHistory(ctx, env)
	if err != nil {
		return nil, err
	}
	defer h.Close()
	for _, idx := range []int{fromIdx, toIdx} {
		if idx < 1 || idx > len(h.entries) {
			return nil, invalidHistoryIndexError(idx, len(h.entries))
		}
	}
	from, err := h.contentAt(ctx, fromIdx)
	if err != nil {
		return nil, err
	}
	to, err := h.contentAt(ctx, toIdx)
	if err != nil {
		return nil, err
	}
	return diffContent(from.Display(h.output), to.Display(h.output)), nil
}

// RestoreHistory publishes the content of a retained revision as a new revision.
func (a *App) RestoreHistory(ctx context.Context, env string, idx int) (err error) {
	defer apperr.NormalizeInto(&err)
	h, err := a.openHistory(ctx, env)
	if err != nil {
		return err
	}
	defer h.Close()
	snapshot, err := h.contentAt(ctx, idx)
	if err != nil {
		return err
	}
	return a.restoreHistory(ctx, h, snapshot)
}

// RestoreHistoryRevision publishes exactly the retained revision shown by the GUI.
func (a *App) RestoreHistoryRevision(ctx context.Context, target EnvironmentTarget, tag string) (err error) {
	defer apperr.NormalizeInto(&err)
	d := digest.NewDigestFromEncoded(digest.SHA384, tag)
	if err := d.Validate(); err != nil || target.WorkspaceID == "" || target.Environment == "" {
		return apperr.New(apperr.CodeInvalidArgument, "a history revision and its environment are required", nil)
	}
	s, resolved, err := a.openEnvironment(ctx, target.Environment)
	if err != nil {
		return err
	}
	if !s.matchesEnvironment(target) {
		s.Close()
		return apperr.New(apperr.CodeConflict, "the history target changed; look at the history again", nil)
	}
	h, err := openHistoryView(ctx, s, resolved.Name)
	if err != nil {
		return err
	}
	defer h.Close()
	for _, entry := range h.entries {
		if entry.Tag == tag {
			snapshot, err := h.content(ctx, d)
			if err != nil {
				return err
			}
			return a.restoreHistory(ctx, h, snapshot)
		}
	}
	return apperr.New(apperr.CodeConflict, "the selected revision is no longer in history; look at the history again", nil)
}

func (a *App) restoreHistory(ctx context.Context, h *historyView, snapshot map[string]string) error {
	s := h.s
	h.s = nil // changeResource closes the session when it finishes.
	cfg := s.cfg
	reopen := func(ctx context.Context) (*session, error) { return a.openSessionWith(ctx, cfg) }
	_, err := a.changeResource(ctx, s, reopen, writeRequest{resource: h.resource, op: "restore", change: func(current environment.Content) error {
		// The environment keeps its current name: restoring a revision from
		// before a rename must not undo the rename.
		maps.DeleteFunc(current, func(k, _ string) bool { return !environment.IsEnvironmentKey(k) })
		maps.Copy(current, snapshot)
		return nil
	}})
	return err
}

func invalidHistoryIndexError(index, count int) error {
	return apperr.New(
		apperr.CodeInvalidArgument,
		fmt.Sprintf("version %d not found (history has %d entries)", index, count),
		apperr.Params{"index": strconv.Itoa(index)},
	)
}

func diffContent(from, to map[string]string) *Diff {
	d := &Diff{}
	for k := range to {
		if _, ok := from[k]; !ok {
			d.Added = append(d.Added, k)
		} else if from[k] != to[k] {
			d.Modified = append(d.Modified, k)
		}
	}
	for k := range from {
		if _, ok := to[k]; !ok {
			d.Removed = append(d.Removed, k)
		}
	}
	sort.Strings(d.Added)
	sort.Strings(d.Removed)
	sort.Strings(d.Modified)
	return d
}
