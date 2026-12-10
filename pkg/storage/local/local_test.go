package local

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/enbu-net/enbu/pkg/storage"
	"github.com/enbu-net/enbu/pkg/storage/storagetest"
)

func TestLocalDiscoverIgnoresForeignFiles(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	st := New(dir)
	ctx := context.Background()
	o := storagetest.Object(storage.KindRequest, storage.RequestScope(1), "head-request", "")
	if err := st.Publish(ctx, o); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"README", "r-short", "r-" + o.Rev.Encoded(), ".pending-x"} {
		if err := os.WriteFile(filepath.Join(dir, revisionDir, name), []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	refs, err := st.DiscoverRequests(ctx)
	if err != nil || len(refs) != 1 || refs[0] != (storage.RequestRef{Scope: o.Scope, Rev: o.Rev}) {
		t.Fatalf("discover = %v %v", refs, err)
	}
}

func TestLocalRejectsCorruptionAndSymlinks(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	st := New(dir)
	ctx := context.Background()
	o := storagetest.Object(storage.KindControl, "", "head-control", "")
	if err := st.Publish(ctx, o); err != nil {
		t.Fatal(err)
	}
	name, err := storage.Name(storage.KindControl, "", o.Rev)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, revisionDir, name)

	if err := os.WriteFile(path, []byte("garbage"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := st.FetchHead(ctx, o.Kind, o.Scope, o.Rev); !errors.Is(err, storage.ErrCorrupt) {
		t.Fatalf("garbage file: %v", err)
	}
	if err := st.Publish(ctx, o); !errors.Is(err, storage.ErrCorrupt) {
		t.Fatalf("publish over a damaged name: %v", err)
	}

	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(dir, "elsewhere")
	if err := os.WriteFile(target, storage.Frame(o), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, path); err != nil {
		t.Skip("symlinks are not available:", err)
	}
	if _, err := st.FetchHead(ctx, o.Kind, o.Scope, o.Rev); err == nil || errors.Is(err, storage.ErrNotFound) {
		t.Fatalf("symlink followed: %v", err)
	}
}

func TestLocalRequestDiscoveryReadsTheNewest(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	revisions := filepath.Join(dir, revisionDir)
	if err := os.MkdirAll(revisions, 0o700); err != nil {
		t.Fatal(err)
	}
	names, want := storagetest.RequestNames(t, storage.MaxRequestRefs+1)
	for _, name := range names {
		if err := os.WriteFile(filepath.Join(revisions, name), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	refs, err := New(dir).DiscoverRequests(t.Context())
	if err != nil || !reflect.DeepEqual(refs, want[:storage.MaxRequestRefs]) {
		t.Fatalf("local discovery: refs=%d err=%v", len(refs), err)
	}
}
