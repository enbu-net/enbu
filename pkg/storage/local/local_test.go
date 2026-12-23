package local

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/enbu-net/enbu/pkg/storage"
	"github.com/enbu-net/enbu/pkg/storage/storagetest"
	"github.com/opencontainers/go-digest"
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

// BenchmarkLocalDiscover measures the name-only listing of a mixed workspace.
func BenchmarkLocalDiscover(b *testing.B) {
	for _, count := range []int{1000, 10000} {
		b.Run(fmt.Sprint(count), func(b *testing.B) {
			dir := b.TempDir()
			path := filepath.Join(dir, revisionDir)
			if err := os.Mkdir(path, 0o700); err != nil {
				b.Fatal(err)
			}
			for i := range count {
				kind := storage.ArtifactControl
				if i%2 == 0 {
					kind = storage.ArtifactCommit
				}
				o := storagetest.Object(kind, fmt.Sprint(i))
				name, err := storage.Name(kind, o.Rev)
				if err != nil {
					b.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(path, name), o.Head, 0o600); err != nil {
					b.Fatal(err)
				}
			}
			st := New(dir)
			b.ReportAllocs()
			b.ResetTimer()
			for range b.N {
				got, err := st.Discover(b.Context(), storage.ArtifactControl)
				if err != nil || len(got) != count/2 {
					b.Fatalf("discover: %d %v", len(got), err)
				}
			}
		})
	}
}

func TestLocalDiscoverAcrossBatches(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	dir := t.TempDir()
	path := filepath.Join(dir, revisionDir)
	if err := os.Mkdir(path, 0o700); err != nil {
		t.Fatal(err)
	}
	var want []digest.Digest
	for i := 512; i >= 0; i-- {
		kind := storage.ArtifactControl
		if i%2 == 0 {
			kind = storage.ArtifactCommit
		}
		o := storagetest.Object(kind, fmt.Sprint(i))
		name, err := storage.Name(kind, o.Rev)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(path, name), o.Head, 0o600); err != nil {
			t.Fatal(err)
		}
		if kind == storage.ArtifactControl {
			want = append(want, o.Rev)
		}
	}
	if err := os.Mkdir(filepath.Join(path, "unrelated"), 0o700); err != nil {
		t.Fatal(err)
	}
	slices.Sort(want)
	st := New(dir)
	got, err := st.Discover(ctx, storage.ArtifactControl)
	if err != nil || !slices.Equal(got, want) {
		t.Fatalf("discover %d, want %d, err=%v", len(got), len(want), err)
	}
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := st.Discover(canceled, storage.ArtifactControl); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled discover: %v", err)
	}

	// Discover checks before every 128-name batch. Cancel on the second
	// check, after the first batch was consumed; no partial list may escape.
	batchCtx, batchCancel := context.WithCancel(ctx)
	defer batchCancel()
	between := &cancelBetweenBatches{Context: batchCtx, cancel: batchCancel}
	got, err = st.Discover(between, storage.ArtifactControl)
	if !errors.Is(err, context.Canceled) || got != nil || between.checks != 2 {
		t.Fatalf("between batches: %d checks, %d refs, err=%v", between.checks, len(got), err)
	}
}

// This test context cancels deterministically at the second cancellation check.
type cancelBetweenBatches struct {
	context.Context
	cancel context.CancelFunc
	checks int
}

func (c *cancelBetweenBatches) Err() error {
	c.checks++
	if c.checks == 2 {
		c.cancel()
	}
	return c.Context.Err()
}
