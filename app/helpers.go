package app

import (
	"context"
	"errors"
	"fmt"
	"io/fs"

	"github.com/enbu-net/enbu/pkg/apperr"
	"github.com/enbu-net/enbu/pkg/config"
	"github.com/enbu-net/enbu/pkg/identity"
	"github.com/enbu-net/enbu/pkg/storage"
)

const DefaultEnvironment = config.DefaultEnvironment

// loadDevice loads this device's keys for workspaceID.
func loadDevice(ctx context.Context, store IdentityStore, workspaceID string) (*identity.Device, error) {
	if store == nil {
		return nil, errors.New("identity store is not initialized")
	}
	d, err := store.Load(ctx, workspaceID)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, apperr.New(apperr.CodeNotInitialized, "no identity found (run 'enbu init' first)", nil)
	}
	if err != nil {
		return nil, identityError(fmt.Errorf("loading identity: %w", err))
	}
	return d, nil
}

func IsNotFoundError(err error) bool {
	return apperr.Is(err, apperr.CodeArtifactNotFound)
}

type ResolvedEnvironment struct {
	Name   string
	Output string
}

// resolveEnvironment finds name, or the current environment for "", among
// the environments cfg holds.
func resolveEnvironment(cfg *config.ProjectConfig, name string) (*ResolvedEnvironment, error) {
	if name == "" {
		name = cfg.CurrentEnvironment()
	}
	env, err := cfg.Environment(name)
	if err != nil {
		return nil, err
	}
	return &ResolvedEnvironment{Name: name, Output: env.Output}, nil
}

func errorsIsNotFound(err error) bool { return errors.Is(err, storage.ErrNotFound) }
