package simulation

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/enbu-net/enbu/pkg/config"
	"github.com/enbu-net/enbu/pkg/policy"
	"github.com/enbu-net/enbu/pkg/storage"
	"github.com/enbu-net/enbu/pkg/wsp"
	"github.com/opencontainers/go-digest"
)

// readersOf are the device IDs the current Control's policy lets read env,
// decided from storage by the oracle itself, not by any device's app. ok is
// false when no device lists env (nobody has written it yet), so every member
// may read it.
func (w *World) readersOf(ctx context.Context, env string) (readers []string, ok bool, err error) {
	var resource string
	for _, d := range w.Devices {
		if d.ID == "" {
			continue
		}
		if r, e := w.resourceOf(ctx, d.App, env); e == nil {
			resource = r
			break
		}
	}
	if resource == "" {
		return nil, false, nil
	}
	d := w.Devices[0]
	cfg, err := config.LoadProjectFrom(d.App.RepositoryDir)
	if err != nil {
		return nil, false, err
	}
	view, err := wsp.LoadControl(ctx, d.Store, cfg.WorkspaceID, digest.Digest(cfg.ControlGenesis), nil)
	if errors.Is(err, storage.ErrNotFound) && d.App.Storage == nil {
		// The native session runs talk to a real registry the oracle has
		// no store for; they keep the default policy and restrict nothing.
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	head, err := view.Head()
	if err != nil {
		return nil, false, err
	}
	decision, err := new(head.Control.WithEnv(resource)).Decision()
	if err != nil {
		return nil, false, err
	}
	var out []string
	for _, p := range head.Principals {
		if decision.Allowed(string(p.ID), policy.EnvRead, policy.Target{Env: resource}) {
			out = append(out, string(p.ID))
		}
	}
	slices.Sort(out)
	return out, true, nil
}

// readers decides once who may read env under the current policy and returns
// the answer per device index, for checks that walk every device: reads do not
// change the Control, so one decision serves the whole walk.
func (w *World) readers(ctx context.Context, env string) (func(i int) bool, error) {
	readers, ok, err := w.readersOf(ctx, env)
	if err != nil {
		return nil, fmt.Errorf("deciding who reads %s: %w", env, err)
	}
	return func(i int) bool { return !ok || slices.Contains(readers, w.Devices[i].ID) }, nil
}
