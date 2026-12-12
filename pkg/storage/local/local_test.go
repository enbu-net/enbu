package local

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/enbu-net/enbu/pkg/storage"
	"github.com/enbu-net/enbu/pkg/storage/storagetest"
)

func TestLocalDiscoverIgnoresForeignFiles(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	st := New(dir)
	ctx := context.Background()
	o := storagetest.Object(storage.ArtifactControl, "head-request")
	if err := st.Publish(ctx, o); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"README", "r-short", "r-" + o.Rev.Encoded(), ".pending-x"} {
		if err := os.WriteFile(filepath.Join(dir, revisionDir, name), []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	refs, err := st.Discover(ctx, o.Kind)
	if err != nil || len(refs) != 1 || refs[0] != o.Rev {
		t.Fatalf("discover = %v %v", refs, err)
	}
}

func TestLocalRejectsCorruptionAndSymlinks(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	st := New(dir)
	ctx := context.Background()
	o := storagetest.Object(storage.ArtifactControl, "head-control")
	if err := st.Publish(ctx, o); err != nil {
		t.Fatal(err)
	}
	name, err := storage.Name(storage.ArtifactControl, o.Rev)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, revisionDir, name)

	if err := os.WriteFile(path, []byte("garbage"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := st.FetchHead(ctx, o.Kind, o.Rev); !errors.Is(err, storage.ErrCorrupt) {
		t.Fatalf("garbage file: %v", err)
	}
	if err := st.Publish(ctx, o); !errors.Is(err, storage.ErrCorrupt) {
		t.Fatalf("publish over a damaged name: %v", err)
	}

	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(dir, "elsewhere")
	if err := os.WriteFile(target, o.Head, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, path); err != nil {
		t.Skip("symlinks are not available:", err)
	}
	if _, err := st.FetchHead(ctx, o.Kind, o.Rev); err == nil || errors.Is(err, storage.ErrNotFound) {
		t.Fatalf("symlink followed: %v", err)
	}
}
