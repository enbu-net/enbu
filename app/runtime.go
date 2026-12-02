package app

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"time"
	"uuid"

	"github.com/enbu-net/enbu/pkg/age"
	"github.com/enbu-net/enbu/pkg/clock"
	"github.com/enbu-net/enbu/pkg/config"
	"github.com/enbu-net/enbu/pkg/fsutil"
	"github.com/enbu-net/enbu/pkg/storage"
)

// Runtime isolates clocks, identifiers and encryption without
// changing process globals. Unset dependencies retain production behavior.
// Encryption injection never bypasses decryption or protocol verification.
type Runtime struct {
	Clock   clock.Clock
	NewID   func() string
	Encrypt func([]byte, []string) ([]byte, error)
	// Random returns n random bytes, for resource keys and nonces.
	Random func(n int) ([]byte, error)
	// OpenStorage opens the backend a valid storage URL names, in place of
	// the OCI and S3 clients. Unlike App.Storage it still lets the device
	// follow a storage migration (followStorage).
	OpenStorage func(storageURL string) (storage.Store, error)
	// StorageURL, when set, is the storage every operation uses instead of
	// enbu.toml's, and the one a new workspace is founded at. A device with
	// one never follows a storage migration. Tests and simulations point a
	// device at a store with it; a person names storage through
	// InitOptions.Storage.
	StorageURL string
	// HTTPTransport, when set, carries the registry requests of ghcr.io
	// storage instead of http.DefaultTransport, so a test routes them to a
	// server of its own without changing a process global.
	HTTPTransport http.RoundTripper
}

func (a *App) httpTransport() http.RoundTripper {
	if a.Runtime == nil {
		return nil
	}
	return a.Runtime.HTTPTransport
}

// runtimeWith is a copy of a's Runtime changed by change.
func (a *App) runtimeWith(change func(*Runtime)) *Runtime {
	var r Runtime
	if a.Runtime != nil {
		r = *a.Runtime
	}
	change(&r)
	return &r
}

// storageOverride is Runtime.StorageURL, or "".
func (a *App) storageOverride() string {
	if a.Runtime == nil {
		return ""
	}
	return a.Runtime.StorageURL
}

func (a *App) now() time.Time {
	return a.clock().Now()
}
func (a *App) clock() clock.Clock {
	if a.Runtime != nil && a.Runtime.Clock != nil {
		return a.Runtime.Clock
	}
	return clock.New()
}
func (a *App) newID() string {
	if a.Runtime != nil && a.Runtime.NewID != nil {
		return a.Runtime.NewID()
	}
	return uuid.NewV4().String()
}
func (a *App) encrypt(p []byte, recipients []string) ([]byte, error) {
	if a.Runtime != nil && a.Runtime.Encrypt != nil {
		return a.Runtime.Encrypt(p, recipients)
	}
	return age.EncryptForPublicKeys(p, recipients)
}
func (a *App) random(n int) ([]byte, error) {
	if a.Runtime != nil && a.Runtime.Random != nil {
		return a.Runtime.Random(n)
	}
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		return nil, err
	}
	return b, nil
}
func (a *App) loadLocalState(id string) (*config.LocalConfig, error) {
	return config.LoadLocalStateFrom(a.LocalStateDir(), id)
}
func (a *App) saveLocalState(id string, c *config.LocalConfig) error {
	return config.SaveLocalStateTo(a.LocalStateDir(), id, c)
}
func (a *App) newProject() *config.ProjectConfig {
	return config.NewProjectWithIDs(a.newID)
}

// lockLocalState serializes the read, change and write of the per-user local
// state, so two enbu processes (a pull in the terminal and the desktop app)
// do not lose each other's change. Close the returned file to unlock.
func (a *App) lockLocalState(ctx context.Context) (*os.File, error) {
	dir := filepath.Join(a.LocalStateDir(), "state")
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
