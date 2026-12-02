// Package fsutil holds file system helpers that behave the same on every
// platform.
package fsutil

import (
	"context"
	"os"
	"path/filepath"
	"time"

	"github.com/enbu-net/enbu/pkg/clock"
)

// renameAttempts and renameBackoff bound how long Rename keeps retrying: seven
// sleeps doubling from 5 ms, about 0.6 s in all, which outlasts a typical
// antivirus scan of a small file.
const (
	renameAttempts = 8
	renameBackoff  = 5 * time.Millisecond
)

// Rename renames oldpath to newpath, replacing newpath if it exists. On
// Windows a replace fails while another process, such as an antivirus scanner,
// the search indexer or another enbu, has newpath open without sharing delete
// access. Those failures pass on their own, so Rename retries them for a short
// while instead of failing the whole operation.
//
// On Unix the rename is then made durable: the directories that hold the old
// and new names are synced, without which ext4, XFS and btrfs may lose the
// rename, and with it a new identity or checkpoint, on a power failure. The
// sync is best effort: the rename has happened by then, and reporting it as
// failed would make callers retry or roll back a change that is in place.
func Rename(oldpath, newpath string) error {
	if err := renameRetrying(oldpath, newpath); err != nil {
		return err
	}
	if !skipSync.Load() {
		_ = syncRenamed(oldpath, newpath)
	}
	return nil
}

// renameRetrying is Rename without the directory sync.
func renameRetrying(oldpath, newpath string) error {
	c := clock.New()
	return retry(func() error { return os.Rename(oldpath, newpath) }, transientRenameError, func(d time.Duration) { _ = clock.Wait(context.Background(), c, d) })
}

// syncRenamed syncs the directory of newpath, and that of oldpath when it is
// another one.
func syncRenamed(oldpath, newpath string) error {
	newDir := filepath.Dir(newpath)
	if err := syncDir(newDir); err != nil {
		return err
	}
	if oldDir := filepath.Dir(oldpath); oldDir != newDir {
		return syncDir(oldDir)
	}
	return nil
}

func retry(op func() error, transient func(error) bool, sleep func(time.Duration)) error {
	delay := renameBackoff
	var err error
	for attempt := 1; ; attempt++ {
		if err = op(); err == nil || !transient(err) || attempt == renameAttempts {
			return err
		}
		sleep(delay)
		delay *= 2
	}
}

// ReadFile is os.ReadFile, retrying the transient failures Rename retries: on
// Windows a reader that opens a file while another process or goroutine
// replaces it gets a sharing violation until the replacement is done.
func ReadFile(path string) ([]byte, error) {
	c := clock.New()
	var b []byte
	err := retry(func() error {
		var err error
		b, err = os.ReadFile(path)
		return err
	}, transientRenameError, func(d time.Duration) { _ = clock.Wait(context.Background(), c, d) })
	return b, err
}
