//go:build enbu_next_candidate

package desktop

import (
	"context"

	"github.com/enbu-net/enbu/app"
)

// Separate candidate desktop port, never part of desktop.Service's
// default exported methods. Explicitly constructed for shared typed
// app status, without changing existing bindings or frontend.
type NextCandidateWorkspace struct{ Workspace *app.NextCandidateWorkspace }

func (w *NextCandidateWorkspace) Status(ctx context.Context) (app.NextCandidateStatus, error) {
	return w.Workspace.Status(ctx)
}
