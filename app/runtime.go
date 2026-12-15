package app

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"

	"github.com/enbu-net/enbu/pkg/clock"
	"github.com/enbu-net/enbu/pkg/config"
	"github.com/enbu-net/enbu/pkg/fsutil"
	"github.com/enbu-net/enbu/pkg/storage"
)

type Runtime struct {
	Clock       clock.Clock
	OpenStorage func(storageURL string) (storage.Store, error)
	StorageURL  string
	// HTTPTransport, when set, carries the registry requests of ghcr.io
	// storage instead of http.DefaultTransport, so a test routes them to a
	// server of its own without changing a process global.
	HTTPTransport http.RoundTripper
	// GHCRDeleteToken obtains a separate Packages API credential after a
	// read-only prune preflight. Registry operations never use it.
	GHCRDeleteToken func() (string, error)
}

func (a *App) httpTransport() http.RoundTripper { return a.Runtime.HTTPTransport }

func (a *App) storageOverride() string { return a.Runtime.StorageURL }

func (a *App) clock() clock.Clock {
	if a.Runtime.Clock != nil {
		return a.Runtime.Clock
	}
	return clock.New()
}

func (a *App) loadLocalState(id string) (*config.LocalConfig, error) {
	return config.LoadLocalStateFrom(a.dataDir(), id)
}
func (a *App) saveLocalState(id string, c *config.LocalConfig) error {
	return config.SaveLocalStateTo(a.dataDir(), id, c)
}

// lockLocalState serializes the read, change and write of the per-user local
// state, so two enbu processes (a pull in the terminal and the desktop app)
// do not lose each other's change. Close the returned file to unlock.
func (a *App) lockLocalState(ctx context.Context) (*fsutil.Lock, error) {
	dir := filepath.Join(a.dataDir(), "state")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, fmt.Errorf("creating state directory: %w", err)
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, err
	}
	defer func() { _ = root.Close() }()
	return fsutil.LockFileContext(ctx, a.clock(), root, "local.lock")
}

// updateLocalState runs change on this user's local state of workspace under
// lockLocalState and saves the result. When change fails nothing is saved;
// errNoChange means it only read, and updateLocalState returns nil.
func (a *App) updateLocalState(ctx context.Context, workspace string, change func(*config.LocalConfig) error) error {
	lock, err := a.lockLocalState(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = lock.Close() }()
	local, err := a.loadLocalState(workspace)
	if err != nil {
		return err
	}
	if err := change(local); errors.Is(err, errNoChange) {
		return nil
	} else if err != nil {
		return err
	}
	return a.saveLocalState(workspace, local)
}

// withFolder opens the workspace's folder for fn. Every file enbu reads or
// writes there goes through the os.Root, so it stays inside the folder.
func (a *App) withFolder(fn func(*os.Root) error) error {
	root, err := os.OpenRoot(a.folder())
	if err != nil {
		return err
	}
	defer func() { _ = root.Close() }()
	return fn(root)
}

var errNoChange = errors.New("nothing changed")
