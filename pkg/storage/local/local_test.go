package local

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"io"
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

// A matching file may be reused, but a wrong, shortened or extended file
// must never be accepted as the originally validated bytes.
func TestCompareLocalWholeFile(t *testing.T) {
	t.Parallel()
	data := bytes.Repeat([]byte{9}, (32<<10)+1)
	for _, tc := range []struct {
		name string
		body []byte
		want error
	}{
		{"equal", data, nil},
		{"wrong-last-byte", append(bytes.Clone(data[:len(data)-1]), 8), storage.ErrCorrupt},
		{"shortened", data[:len(data)-1], io.ErrUnexpectedEOF},
		{"extended", append(bytes.Clone(data), 9), storage.ErrCorrupt},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			path := filepath.Join(t.TempDir(), "head")
			if err := os.WriteFile(path, tc.body, 0o600); err != nil {
				t.Fatal(err)
			}
			file, err := os.Open(path)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = file.Close() }()
			if err := compareLocal(file, int64(len(data)), data); !errors.Is(err, tc.want) {
				t.Fatalf("got %v, want %v", err, tc.want)
			}
		})
	}
}

func BenchmarkLocalReadback(b *testing.B) {
	const kind = storage.ArtifactPage
	data := bytes.Repeat([]byte{9}, 1<<20)
	id := storage.Sum(data)
	path := filepath.Join(b.TempDir(), "head")
	if err := os.WriteFile(path, data, 0o600); err != nil {
		b.Fatal(err)
	}
	file, err := os.Open(path)
	if err != nil {
		b.Fatal(err)
	}
	defer func() { _ = file.Close() }()
	b.Run("Digest", func(b *testing.B) {
		b.ReportAllocs()
		b.SetBytes(int64(len(data)))
		for b.Loop() {
			if err := kind.VerifyHead(file, int64(len(data)), id); err != nil {
				b.Fatal(err)
			}
		}
	})
	b.Run("Exact", func(b *testing.B) {
		b.ReportAllocs()
		b.SetBytes(int64(len(data)))
		for b.Loop() {
			if _, err := file.Seek(0, io.SeekStart); err != nil {
				b.Fatal(err)
			}
			if err := compareLocal(file, int64(len(data)), data); err != nil {
				b.Fatal(err)
			}
		}
	})
}

// Benchmark the full local Publish path, including address checks, file I/O and readback.
func BenchmarkPublishOneMiB(b *testing.B) {
	for _, fresh := range []bool{true, false} {
		name := "Repeat"
		if fresh {
			name = "Fresh"
		}
		b.Run(name, func(b *testing.B) {
			s := New(b.TempDir())
			data := bytes.Repeat([]byte{7}, 1<<20)
			obj := storage.Object{Kind: storage.ArtifactPage, Head: data, Rev: storage.Sum(data)}
			if !fresh {
				if err := s.Publish(b.Context(), obj); err != nil {
					b.Fatal(err)
				}
			}
			var i uint64
			b.ReportAllocs()
			b.SetBytes(int64(len(data)))
			for b.Loop() {
				if fresh {
					binary.LittleEndian.PutUint64(data, i)
					obj.Rev = storage.Sum(data)
					i++
				}
				if err := s.Publish(b.Context(), obj); err != nil {
					b.Fatal(err)
				}
				if fresh {
					b.StopTimer()
					if err := s.Delete(b.Context(), obj.Kind, obj.Rev); err != nil {
						b.Fatal(err)
					}
					b.StartTimer()
				}
			}
		})
	}
}
