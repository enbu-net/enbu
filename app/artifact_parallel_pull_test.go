package app

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/enbu-net/enbu/app/apptest"
	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/storage"
	"github.com/enbu-net/enbu/pkg/storage/storagetest"
	"github.com/opencontainers/go-digest"
)

// During pull, require two remote chunk fetches to arrive before either
// can finish. A cache wrapper that loses the backend capability deadlocks
// until the bounded test context expires.
type parallelPullStore struct {
	storage.Store
	enabled atomic.Bool
	active  atomic.Int32
	peak    atomic.Int32
	pair    chan struct{}
	once    sync.Once
}

func (s *parallelPullStore) PrefersParallelReads() bool { return true }

func (s *parallelPullStore) FetchHead(ctx context.Context, kind storage.Kind, rev digest.Digest) ([]byte, error) {
	if kind == storage.ArtifactChunk && s.enabled.Load() {
		active := s.active.Add(1)
		defer s.active.Add(-1)
		for peak := s.peak.Load(); active > peak && !s.peak.CompareAndSwap(peak, active); peak = s.peak.Load() {
		}
		if active >= 2 {
			s.once.Do(func() { close(s.pair) })
		}
		select {
		case <-s.pair:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	return s.Store.FetchHead(ctx, kind, rev)
}

func TestArtifactPullRetainsRemoteParallelChunkReads(t *testing.T) {
	t.Parallel()
	backend := &parallelPullStore{Store: storagetest.NewMemory(), pair: make(chan struct{})}
	a := &App{DataDir: t.TempDir(), RepositoryDir: t.TempDir(), Identities: &apptest.Identities{}, Storage: backend}
	loc, err := a.ArtifactInit(t.Context(), "s3://test")
	if err != nil {
		t.Fatal(err)
	}
	data := bytes.Repeat([]byte{9}, 5<<20)
	const name = "blob.bin"
	_, err = a.ArtifactApply(t.Context(), loc, []ArtifactInput{{
		ID: artifact.ID{1}, Source: bytes.NewReader(data),
		Metadata: artifact.Metadata{Name: name, Mode: artifact.Opaque, MediaType: "application/octet-stream", Tags: []string{}, Annotations: map[string]string{}},
	}})
	if err != nil {
		t.Fatal(err)
	}
	backend.enabled.Store(true)
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	written, err := a.ArtifactPull(ctx, loc, []string{name})
	if err != nil || len(written) != 1 || written[0] != name || backend.peak.Load() != 2 {
		t.Fatalf("pull: %v, peak %d, err %v", written, backend.peak.Load(), err)
	}
	got, err := os.ReadFile(filepath.Join(a.RepositoryDir, name))
	if err != nil || !bytes.Equal(got, data) {
		t.Fatalf("installed %d bytes: %v", len(got), err)
	}
}

func TestArtifactCachesForwardOnlyOptedInParallelReads(t *testing.T) {
	t.Parallel()
	for _, backend := range []storage.Store{storagetest.NewMemory(), &parallelPullStore{Store: storagetest.NewMemory(), pair: make(chan struct{})}} {
		want := storage.PrefersParallelReads(backend)
		for _, cached := range []storage.Store{withManagementCache(backend, t.TempDir()), artifactCache(backend, t.TempDir())} {
			if storage.PrefersParallelReads(cached) != want || storage.PrefersParallelReads(storage.Operation(cached)) != want {
				t.Fatalf("cache capability changed (want %t)", want)
			}
		}
	}
}
