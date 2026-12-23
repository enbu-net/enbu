package storage_test

import (
	"bytes"
	"errors"
	"io"
	"testing"

	"github.com/enbu-net/enbu/pkg/storage"
)

func TestVerifyHeadMatchesReadHead(t *testing.T) {
	t.Parallel()
	for _, size := range []int{0, 1, 31, 32 << 10, (32 << 10) + 1, 1 << 20} {
		data := bytes.Repeat([]byte{42}, size)
		digest := storage.Sum(data)
		for _, n := range []int64{int64(size), int64(size) + 1, int64(size) - 1, storage.ArtifactPage.HeadLimit() + 1} {
			for _, rev := range []bool{true, false} {
				want := digest
				if !rev {
					want = storage.Sum([]byte("wrong"))
				}
				_, readErr := storage.ArtifactPage.ReadHead(bytes.NewReader(data), n, want)
				gotErr := storage.ArtifactPage.VerifyHead(bytes.NewReader(data), n, want)
				if !errors.Is(gotErr, readErr) {
					t.Fatalf("size %d declared %d valid digest %v: VerifyHead %v, ReadHead %v", size, n, rev, gotErr, readErr)
				}
			}
		}
	}
}

// A short read on a later, otherwise empty chunk must be classified as
// UnexpectedEOF, just like reading the full declared frame at once.
func TestVerifyHeadTruncatedAfterFullChunks(t *testing.T) {
	t.Parallel()
	data := bytes.Repeat([]byte{42}, 64<<10)
	size := int64(len(data)) + 1
	rev := storage.Sum(data)
	_, readErr := storage.ArtifactPage.ReadHead(bytes.NewReader(data), size, rev)
	if !errors.Is(readErr, io.ErrUnexpectedEOF) {
		t.Fatalf("ReadHead: %v", readErr)
	}
	if err := storage.ArtifactPage.VerifyHead(bytes.NewReader(data), size, rev); !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatalf("VerifyHead: %v", err)
	}
}

func BenchmarkVerifyHead(b *testing.B) {
	data := bytes.Repeat([]byte{42}, 1<<20)
	rev := storage.Sum(data)
	b.ReportAllocs()
	for b.Loop() {
		if err := storage.ArtifactPage.VerifyHead(bytes.NewReader(data), int64(len(data)), rev); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkReadHeadDiscard(b *testing.B) {
	data := bytes.Repeat([]byte{42}, 1<<20)
	rev := storage.Sum(data)
	b.ReportAllocs()
	for b.Loop() {
		if _, err := storage.ArtifactPage.ReadHead(bytes.NewReader(data), int64(len(data)), rev); err != nil {
			b.Fatal(err)
		}
	}
}
