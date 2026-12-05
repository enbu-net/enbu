package app

import (
	"context"

	"github.com/enbu-net/enbu/pkg/apperr"
	"github.com/enbu-net/enbu/pkg/environment"
)

// SyncEnvironment writes env with nothing changed, which always publishes a
// revision: tests use it to make a device write. No frontend offers it, so it
// is not a method of App, which desktop.Service and enbu rpc expose: any
// write brings an environment up to date, and push with nothing changed
// publishes only when the environment needs it. It carries no build tag
// because the coverage run drops tagged files of the packages a test imports.
func SyncEnvironment(ctx context.Context, a *App, env string) (err error) {
	defer apperr.NormalizeInto(&err)
	return a.changeEnvironment(ctx, Env(env), writeRequest{op: OpSync, change: func(environment.Content) error { return nil }})
}
