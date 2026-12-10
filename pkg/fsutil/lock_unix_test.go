//go:build linux || darwin || freebsd || openbsd || netbsd || dragonfly

package fsutil

import (
	"path/filepath"
	"testing"

	"golang.org/x/sys/unix"
)

// A process forked while the lock is held shares its open file until it
// execs; closing the lock must release it anyway, or a waiter with a stopped
// clock never retries.
func TestClosingALockReleasesItWhileACopyIsOpen(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "x.lock")
	lock, err := LockFile(path, true)
	if err != nil {
		t.Fatal(err)
	}
	copied, err := unix.Dup(int(lock.f.Fd()))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = unix.Close(copied) }()
	if err := lock.Close(); err != nil {
		t.Fatal(err)
	}
	again, err := LockFile(path, false)
	if err != nil {
		t.Fatalf("the lock is still held through the copy: %v", err)
	}
	if err := again.Close(); err != nil {
		t.Fatal(err)
	}
}
