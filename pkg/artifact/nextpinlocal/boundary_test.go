package nextpinlocal

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestCandidatePinDirectoryReplacementKeepsCapability(t *testing.T) {
	t.Parallel()
	r := actualPinReceipts(t, false)
	parent := t.TempDir()
	original := filepath.Join(parent, "original")
	moved := filepath.Join(parent, "moved")
	if err := os.Mkdir(original, 0o700); err != nil {
		t.Fatal(err)
	}
	s := openTestPin(t, original)
	mustCommitPin(t, s, r.genesis, 0)
	if err := os.Rename(original, moved); err != nil {
		if runtime.GOOS == "windows" {
			t.Skip("OS denies moving an open directory capability")
		}
		t.Fatal(err)
	}
	if err := os.Mkdir(original, 0o700); err != nil {
		t.Fatal(err)
	}
	sentinel := []byte("replacement directory must not be modified")
	if err := os.WriteFile(filepath.Join(original, pinName), sentinel, 0o600); err != nil {
		t.Fatal(err)
	}
	cut := mustCommitPin(t, s, r.cut, 1)
	raw, err := os.ReadFile(filepath.Join(original, pinName))
	if err != nil || !bytes.Equal(raw, sentinel) {
		t.Fatal("replacement directory changed", err)
	}
	fresh := openTestPin(t, moved)
	got, err := fresh.Read(t.Context())
	if err != nil || got == nil || *got != *cut {
		t.Fatal(got, err)
	}
	if runtime.GOOS != "windows" {
		info, err := os.Stat(filepath.Join(moved, pinName))
		if err != nil || info.Mode().Perm() != 0o600 {
			t.Fatal(info, err)
		}
	}
}
func TestCandidatePinRejectsSymlinkStateAndLock(t *testing.T) {
	t.Parallel()
	r := actualPinReceipts(t, false)
	for _, name := range []string{pinName, lockName} {
		dir := t.TempDir()
		// Both an in-directory and an external symlink are rejected.
		// The lock marker intentionally points inside the dedicated
		// directory; the pin points outside and must not be escaped.
		theirDir := dir
		if name == pinName {
			theirDir = t.TempDir()
		}
		target := filepath.Join(theirDir, "untouched")
		sentinel := []byte("do not read or modify through symlink")
		if err := os.WriteFile(target, sentinel, 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(target, filepath.Join(dir, name)); err != nil {
			if runtime.GOOS == "windows" {
				t.Skip("symlink creation unavailable on this Windows environment")
			}
			t.Fatal(err)
		}
		s := openTestPin(t, dir)
		if p, err := s.Read(t.Context()); p != nil || !errors.Is(err, ErrPinFileBoundary) {
			t.Fatal(p, err)
		}
		if p, err := s.Commit(t.Context(), r.genesis, 0); p != nil || !errors.Is(err, ErrPinFileBoundary) {
			t.Fatal(p, err)
		}
		raw, err := os.ReadFile(target)
		if err != nil || !bytes.Equal(raw, sentinel) {
			t.Fatal("symlink target modified", err)
		}
	}
}
func TestCandidatePinRechecksExactLockBeforeRename(t *testing.T) {
	t.Parallel()
	r := actualPinReceipts(t, false)
	dir := t.TempDir()
	s := openTestPin(t, dir)
	gen := mustCommitPin(t, s, r.genesis, 0)
	_, err := s.commit(t.Context(), r.cut, 1, func() error {
		if err := os.Rename(filepath.Join(dir, lockName), filepath.Join(dir, "retired-lock")); err != nil {
			return err
		}
		return os.WriteFile(filepath.Join(dir, lockName), []byte{}, 0o600)
	})
	if err == nil {
		t.Fatal("changed lock accepted")
	}
	if runtime.GOOS != "windows" && !errors.Is(err, ErrPinFileBoundary) {
		t.Fatal(err)
	}
	p, err := s.Read(t.Context())
	if err != nil || p == nil || *p != *gen {
		t.Fatal(p, err)
	}
}
