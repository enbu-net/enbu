package fsutil

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"time"

	"github.com/enbu-net/enbu/pkg/clock"
)

// Lock is an exclusive process lock on a file, held until Close.
type Lock struct{ f *os.File }

// Close releases the lock, then closes the file. On Unix it releases the lock
// first: a process another goroutine forks at that moment shares the open
// file until it execs, and would otherwise hold the lock that long. Windows
// hands a child no handle it did not mark inheritable, so closing is enough
// there. Like closing a file, closing a lock twice fails the second time.
func (l *Lock) Close() error {
	return errors.Join(unlockFile(l.f), l.f.Close())
}

// LockFile takes an exclusive process lock until the returned lock is closed.
// Keep the file in place: unlinking it would let concurrent callers lock
// different inodes. The OS releases the lock when the descriptor or process dies.
func LockFile(path string, wait bool) (*Lock, error) {
	return openLock(path, os.O_CREATE|os.O_RDWR, wait)
}

// LockBusy reports whether err is a lock that another process holds, from a
// LockFile or LockExisting that did not wait.
func LockBusy(err error) bool { return lockBusy(err) }

// LockExisting takes a lock without creating a marker or requiring write access.
func LockExisting(path string, wait bool) (*Lock, error) {
	return openLock(path, os.O_RDONLY, wait)
}

func openLock(path string, flags int, wait bool) (*Lock, error) {
	f, err := os.OpenFile(path, flags, 0o600)
	if err != nil {
		return nil, err
	}
	if err := lockFile(f, wait); err != nil {
		_ = f.Close()
		return nil, err
	}
	return &Lock{f: f}, nil
}

// createLock opens the lock file, creating it. macOS can fail an open that
// creates a file another thread creates at the same moment with ENOENT, though
// the folder exists, so it tries a few times.
func createLock(root *os.Root, path string) (*os.File, error) {
	var err error
	for range 8 {
		var f *os.File
		if f, err = root.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600); !errors.Is(err, fs.ErrNotExist) {
			return f, err
		}
	}
	return nil, err
}

// LockFileContext waits for an exclusive lock without blocking cancellation.
func LockFileContext(ctx context.Context, c clock.Clock, root *os.Root, path string) (*Lock, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	f, err := createLock(root, path)
	if err != nil {
		return nil, err
	}
	if ctx.Done() == nil {
		if err := lockFile(f, true); err != nil {
			_ = f.Close()
			return nil, err
		}
		return &Lock{f: f}, nil
	}
	for ctx.Err() == nil {
		err = lockFile(f, false)
		if err == nil {
			if err = ctx.Err(); err == nil {
				return &Lock{f: f}, nil
			}
			break
		}
		if !lockBusy(err) {
			_ = f.Close()
			return nil, err
		}
		if err = clock.Wait(ctx, c, 25*time.Millisecond); err != nil {
			break
		}
	}
	_ = f.Close()
	return nil, ctx.Err()
}
