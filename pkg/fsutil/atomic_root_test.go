package fsutil

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestAtomicRootSingleBasenameAndInterruption(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = root.Close() }()
	for _, name := range []string{"", "..", "../outside", "nested/name", "."} {
		if err := WriteFileAtomicRootWith(root, name, []byte("x"), 0o600, AtomicOptions{}); !errors.Is(err, os.ErrInvalid) {
			t.Fatal(name, err)
		}
	}
	if err := WriteFileAtomicRootWith(root, "pin", []byte("old"), 0o600, AtomicOptions{}); err != nil {
		t.Fatal(err)
	}
	interrupt := errors.New("before rooted rename")
	if err := WriteFileAtomicRootWith(root, "pin", []byte("new"), 0o600, AtomicOptions{BeforeRename: func() error { return interrupt }}); !errors.Is(err, interrupt) {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(filepath.Join(dir, "pin"))
	if err != nil || string(raw) != "old" {
		t.Fatal(raw, err)
	}
	files, err := os.ReadDir(dir)
	if err != nil || len(files) != 1 {
		t.Fatal(files, err)
	}
}
