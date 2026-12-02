package fsutil

import (
	"errors"
	"os"
	"path/filepath"
	"sync/atomic"
)

// skipSync turns every sync of this process off; see SkipSyncInTests.
var skipSync atomic.Bool

// SkipSyncInTests stops this process from syncing files and directories
// after writing them. A sync only matters when the machine loses power, which
// no test does, and it costs most of the time of tests that write state. Call
// it from TestMain, before any test runs; never from a program.
func SkipSyncInTests() { skipSync.Store(true) }

// Sync syncs f, unless SkipSyncInTests turned syncs off.
func Sync(f *os.File) error {
	if skipSync.Load() {
		return nil
	}
	return f.Sync()
}

// TempPrefix starts the name of every temporary file WriteFileAtomic creates.
const TempPrefix = ".enbu-tmp-"

// AtomicOptions adjusts WriteFileAtomicWith.
type AtomicOptions struct {
	// Prepare runs on the temporary file before its mode is set and data is
	// written, for example to give it the owner of the file it replaces.
	Prepare func(*os.File) error
	// BeforeRename runs once data is synced and the file closed. An error
	// leaves path untouched.
	BeforeRename func() error
	// NoSync skips syncing the file and its directory, for a cache that is
	// rebuilt when lost: a sync costs milliseconds on Windows, and caches are
	// written often. A reader still sees the old content or the new, never part.
	NoSync bool
}

// WriteFileAtomic replaces path with data through a synced temporary file in
// the same directory, which then gets mode perm. A failure leaves the old file
// intact, and a reader sees either the old content or the new, never part.
// The directory must exist.
func WriteFileAtomic(path string, data []byte, perm os.FileMode) error {
	return WriteFileAtomicWith(path, data, perm, AtomicOptions{})
}

// WriteFileAtomicWith is WriteFileAtomic with the steps of opts.
func WriteFileAtomicWith(path string, data []byte, perm os.FileMode, opts AtomicOptions) error {
	opts.NoSync = opts.NoSync || skipSync.Load()
	tmp, err := os.CreateTemp(filepath.Dir(path), TempPrefix+"*")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(tmp.Name()) }()
	if opts.Prepare != nil {
		err = opts.Prepare(tmp)
	}
	if err == nil {
		err = tmp.Chmod(perm)
	}
	if err == nil {
		if _, err = tmp.Write(data); err == nil && !opts.NoSync {
			err = tmp.Sync()
		}
	}
	if err = errors.Join(err, tmp.Close()); err != nil {
		return err
	}
	if opts.BeforeRename != nil {
		if err := opts.BeforeRename(); err != nil {
			return err
		}
	}
	if opts.NoSync {
		return renameRetrying(tmp.Name(), path)
	}
	return Rename(tmp.Name(), path)
}
