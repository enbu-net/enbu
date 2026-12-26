//go:build fixture

package nextmemberlocal

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestMemberPendingRootedBoundaryAndConflicts(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	s, e := Open(dir)
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { _ = s.Close() })
	ctx := t.Context()
	raw := []byte("synthetic mechanical fixture only")
	other := []byte("different bytes")
	if e = os.Mkdir(filepath.Join(dir, pendingName), 0o700); e != nil {
		t.Fatal(e)
	}
	if _, e = s.Read(ctx); !errors.Is(e, ErrMemberPendingBoundary) {
		t.Fatal("directory read", e)
	}
	if e = s.StageSignedBytesCrashFixture(ctx, raw, nil, nil); !errors.Is(e, ErrMemberPendingBoundary) {
		t.Fatal("directory stage", e)
	}
	if e = os.Remove(filepath.Join(dir, pendingName)); e != nil {
		t.Fatal(e)
	}
	// If symlink creation is supported by this OS account, check the
	// stronger actual boundary too; the directory and CAS are always
	// tested. Windows privilege limitations do not relax actual store.
	outside := filepath.Join(t.TempDir(), "outside")
	if e = os.WriteFile(outside, other, 0o600); e != nil {
		t.Fatal(e)
	}
	if e = os.Symlink(outside, filepath.Join(dir, pendingName)); e == nil {
		if _, e = s.Read(ctx); !errors.Is(e, ErrMemberPendingBoundary) {
			t.Fatal("symlink read", e)
		}
		if e = s.StageSignedBytesCrashFixture(ctx, raw, nil, nil); !errors.Is(e, ErrMemberPendingBoundary) {
			t.Fatal("symlink stage", e)
		}
		got, e := os.ReadFile(outside)
		if e != nil || !bytes.Equal(got, other) {
			t.Fatal("outside changed", e)
		}
		if e = os.Remove(filepath.Join(dir, pendingName)); e != nil {
			t.Fatal(e)
		}
	} else {
		t.Log("OS account did not grant symlink fixture creation", e)
	}
	// Non-cooperating replacement detected by exact basename CAS
	// before rename; no claim of safety against arbitrary local OS
	// races outside the cooperating-lock/intact-state model.
	e = s.StageSignedBytesCrashFixture(ctx, raw, func() error {
		return os.WriteFile(filepath.Join(dir, pendingName), other, 0o600)
	}, nil)
	if !errors.Is(e, ErrMemberPendingConflict) {
		t.Fatal("stage race", e)
	}
	got, e := s.Read(ctx)
	if e != nil || !bytes.Equal(got, other) {
		t.Fatal("overwritten", e)
	}
	e = s.CompleteSignedBytesCrashFixture(ctx, other, func() error {
		return os.WriteFile(filepath.Join(dir, pendingName), raw, 0o600)
	}, nil)
	if !errors.Is(e, ErrMemberPendingConflict) {
		t.Fatal("cleanup race", e)
	}
	got, e = s.Read(ctx)
	if e != nil || !bytes.Equal(got, raw) {
		t.Fatal("wrong bytes removed", e)
	}
}

func TestMemberPendingDedicatedLockReplacement(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	s, e := Open(dir)
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { _ = s.Close() })
	ctx := t.Context()
	// Actual lock inode replacement before stage. Some Windows lock
	// semantics disallow renaming an open lock; such refusal is also
	// safe, but no successful stage is allowed.
	raw := []byte("synthetic mechanical fixture")
	e = s.StageSignedBytesCrashFixture(ctx, raw, func() error {
		if err := os.Rename(filepath.Join(dir, lockName), filepath.Join(dir, "old-lock")); err != nil {
			return err
		}
		return os.WriteFile(filepath.Join(dir, lockName), nil, 0o600)
	}, nil)
	if e == nil {
		t.Fatal("replaced lock accepted")
	}
	if _, e = s.Read(ctx); !errors.Is(e, ErrNoMemberPending) {
		t.Fatal("unexpected staged file", e)
	}
}
