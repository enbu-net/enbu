// Package devicestate keeps, on this device, what the workspace protocol
// decides must outlive one operation: the heads a device accepted
// (Checkpoints) and the trust roots it pinned (Trust). pkg/wsp decides what
// they hold and when they change (wsp.Checkpoint, wsp.Pins); this package
// only reads, locks and replaces the files they live in.
package devicestate

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"time"

	"github.com/enbu-net/enbu/pkg/clock"
	"github.com/enbu-net/enbu/pkg/fsutil"
)

// lockTimeout bounds the wait for another process's update of a file.
const lockTimeout = 5 * time.Second

// lock takes an exclusive OS lock on path+".lock", waiting up to lockTimeout
// or until ctx ends, and returns the function that releases it.
func lock(ctx context.Context, path string, c clock.Clock) (func(), error) {
	if c == nil {
		c = clock.New()
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, err
	}
	defer func() { _ = root.Close() }()
	ctx, cancel := clock.WithTimeout(ctx, c, lockTimeout)
	defer cancel()
	f, err := fsutil.LockFileContext(ctx, c, root, filepath.Base(path)+".lock")
	if err != nil {
		return nil, err
	}
	return func() { _ = f.Close() }, nil
}

// read returns the bytes of path, or nil when there is no such file.
func read(path string) ([]byte, error) {
	b, err := fsutil.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	return b, err
}

// write replaces path with b through a synced temporary file.
func write(path string, b []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	return fsutil.WriteFileAtomic(path, b, 0o600)
}
