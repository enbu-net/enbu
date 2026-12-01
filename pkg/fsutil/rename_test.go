package fsutil

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"
)

var errBusy = errors.New("busy")

func isBusy(err error) bool { return errors.Is(err, errBusy) }

func TestRetryStopsOnSuccess(t *testing.T) {
	t.Parallel()
	calls := 0
	var slept []time.Duration
	err := retry(func() error {
		calls++
		if calls < 3 {
			return errBusy
		}
		return nil
	}, isBusy, func(d time.Duration) { slept = append(slept, d) })
	if err != nil {
		t.Fatalf("retry: %v", err)
	}
	if calls != 3 {
		t.Fatalf("calls = %d, want 3", calls)
	}
	if want := []time.Duration{renameBackoff, 2 * renameBackoff}; len(slept) != 2 || slept[0] != want[0] || slept[1] != want[1] {
		t.Fatalf("slept %v, want %v", slept, want)
	}
}

func TestRetryGivesUpAfterLimit(t *testing.T) {
	t.Parallel()
	calls := 0
	err := retry(func() error { calls++; return errBusy }, isBusy, func(time.Duration) {})
	if !errors.Is(err, errBusy) {
		t.Fatalf("err = %v, want errBusy", err)
	}
	if calls != renameAttempts {
		t.Fatalf("calls = %d, want %d", calls, renameAttempts)
	}
}

func TestRetryDoesNotRetryPermanentErrors(t *testing.T) {
	t.Parallel()
	permanent := errors.New("permanent")
	calls := 0
	err := retry(func() error { calls++; return permanent }, isBusy, func(time.Duration) { t.Fatal("slept on a permanent error") })
	if !errors.Is(err, permanent) || calls != 1 {
		t.Fatalf("err = %v after %d calls, want permanent after 1", err, calls)
	}
}

func TestRenameReplacesTarget(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	from, to := filepath.Join(dir, "from"), filepath.Join(dir, "to")
	if err := os.WriteFile(from, []byte("new"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(to, []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := Rename(from, to); err != nil {
		t.Fatalf("Rename: %v", err)
	}
	if b, err := os.ReadFile(to); err != nil || string(b) != "new" {
		t.Fatalf("target = %q, %v; want new", b, err)
	}
	if _, err := os.Stat(from); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("source still exists: %v", err)
	}
}

func TestRenameReportsMissingSource(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	if err := Rename(filepath.Join(dir, "missing"), filepath.Join(dir, "to")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("err = %v, want not exist", err)
	}
}

func TestRenameAcrossDirectories(t *testing.T) {
	t.Parallel()
	from := filepath.Join(t.TempDir(), "a")
	to := filepath.Join(t.TempDir(), "b")
	if err := os.WriteFile(from, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := Rename(from, to); err != nil {
		t.Fatalf("Rename: %v", err)
	}
	if b, err := os.ReadFile(to); err != nil || string(b) != "x" {
		t.Fatalf("renamed file = %q, %v", b, err)
	}
}

func TestSyncDirOfMissingDirectoryFails(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("Windows does not sync directories")
	}
	if err := syncDir(filepath.Join(t.TempDir(), "missing")); err == nil {
		t.Fatal("syncDir of a missing directory succeeded")
	}
}

func TestReadFileReadsAndReportsMissingFiles(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "file")
	if _, err := ReadFile(path); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("missing file: %v", err)
	}
	if err := os.WriteFile(path, []byte("content"), 0o600); err != nil {
		t.Fatal(err)
	}
	if b, err := ReadFile(path); err != nil || string(b) != "content" {
		t.Fatalf("ReadFile = %q, %v", b, err)
	}
}
