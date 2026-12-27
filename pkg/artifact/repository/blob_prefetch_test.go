package repository

import (
	"bytes"
	"context"
	"errors"
	"io"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/enbu-net/enbu/pkg/age"
	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/storage"
	"github.com/enbu-net/enbu/pkg/storage/storagetest"
	"github.com/opencontainers/go-digest"
)

type blobProbeStore struct {
	storage.Store
	gate                chan struct{}
	once                sync.Once
	active, peak, calls atomic.Int64
	delay               time.Duration
}

func (s *blobProbeStore) PrefersParallelReads() bool { return s.gate != nil || s.delay > 0 }

func (s *blobProbeStore) FetchHead(ctx context.Context, k storage.Kind, rev digest.Digest) ([]byte, error) {
	if k != storage.ArtifactChunk {
		return s.Store.FetchHead(ctx, k, rev)
	}
	s.calls.Add(1)
	active := s.active.Add(1)
	defer s.active.Add(-1)
	for peak := s.peak.Load(); active > peak && !s.peak.CompareAndSwap(peak, active); peak = s.peak.Load() {
	}
	if s.gate != nil {
		if active >= 2 {
			s.once.Do(func() { close(s.gate) })
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-s.gate:
		}
	}
	if s.delay > 0 {
		timer := time.NewTimer(s.delay)
		defer timer.Stop()
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-timer.C:
		}
	}
	return s.Store.FetchHead(ctx, k, rev)
}

func blobFixture(tb testing.TB, width, count int) (*Epoch, *storagetest.Memory, *artifact.BlobReference, []byte, *manifest) {
	tb.Helper()
	keys, err := age.GenerateKeyPair()
	if err != nil {
		tb.Fatal(err)
	}
	e := &Epoch{Workspace: artifact.ID{1}, Scope: artifact.ID{2}, Keys: artifact.Digest{3}, Identity: keys.Identity, Recipient: keys.PublicKey}
	store := storagetest.NewMemory()
	data := make([]byte, width*count)
	for i := range count {
		for j := i * width; j < (i+1)*width; j++ {
			data[j] = byte(i + 1)
		}
	}
	ref, err := e.storeBlob(tb.Context(), store, bytes.NewReader(data), width, manifestFanout)
	if err != nil {
		tb.Fatal(err)
	}
	var m manifest
	if err := e.get(tb.Context(), store, storage.ArtifactManifest, ref.Manifest, &m); err != nil {
		tb.Fatal(err)
	}
	return e, store, ref, data, &m
}

func TestBlobChunkPrefetchPreservesOrderAndBounds(t *testing.T) {
	t.Parallel()
	for _, count := range []int{2, 5} {
		t.Run(strconv.Itoa(count), func(t *testing.T) {
			t.Parallel()
			e, store, ref, data, _ := blobFixture(t, 4<<10, count)
			probe := &blobProbeStore{Store: store, gate: make(chan struct{})}
			ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
			defer cancel()
			var out bytes.Buffer
			if err := e.LoadBlob(ctx, probe, ref, &out); err != nil || !bytes.Equal(out.Bytes(), data) {
				t.Fatalf("ordered blob: %v", err)
			}
			if probe.peak.Load() != 2 || probe.calls.Load() != int64(count) {
				t.Fatalf("peak %d requests %d", probe.peak.Load(), probe.calls.Load())
			}
		})
	}
}

func TestBlobChunkPrefetchRejectsMissingBeforeLaterChunk(t *testing.T) {
	t.Parallel()
	const width = 4096
	e, store, ref, data, m := blobFixture(t, width, 4)
	if err := store.Delete(t.Context(), storage.ArtifactChunk, address(m.Children[1].Object)); err != nil {
		t.Fatal(err)
	}
	probe := &blobProbeStore{Store: store, delay: time.Nanosecond}
	var out bytes.Buffer
	if err := e.LoadBlob(t.Context(), probe, ref, &out); !errors.Is(err, storage.ErrNotFound) {
		t.Fatalf("missing: %v", err)
	}
	if !bytes.Equal(out.Bytes(), data[:width]) {
		t.Fatal("later chunk was written before missing chunk")
	}
}

func TestBlobLocalReadsStaySequential(t *testing.T) {
	t.Parallel()
	e, store, ref, data, _ := blobFixture(t, 4<<10, 5)
	probe := &blobProbeStore{Store: store}
	var out bytes.Buffer
	if err := e.LoadBlob(t.Context(), probe, ref, &out); err != nil || !bytes.Equal(out.Bytes(), data) {
		t.Fatalf("ordered blob: %v", err)
	}
	if probe.peak.Load() != 1 || probe.calls.Load() != 5 {
		t.Fatalf("peak %d requests %d", probe.peak.Load(), probe.calls.Load())
	}
}

func BenchmarkBlobChunkPrefetch(b *testing.B) {
	benchmarkBlobChunks(b, 20*time.Millisecond, 256<<10, 8)
}

func BenchmarkBlobChunkPrefetchLocal(b *testing.B) { benchmarkBlobChunks(b, 0, 256<<10, 8) }

func BenchmarkBlobChunkPrefetchLarge(b *testing.B) {
	benchmarkBlobChunks(b, 20*time.Millisecond, chunkBytes, 5)
}

func BenchmarkBlobChunkPrefetchLargeLocal(b *testing.B) { benchmarkBlobChunks(b, 0, chunkBytes, 5) }

func benchmarkBlobChunks(b *testing.B, delay time.Duration, width, count int) {
	b.Helper()
	e, store, ref, _, _ := blobFixture(b, width, count)
	probe := &blobProbeStore{Store: store, delay: delay}
	b.ReportAllocs()
	for b.Loop() {
		if err := e.LoadBlob(b.Context(), probe, ref, io.Discard); err != nil {
			b.Fatal(err)
		}
	}
}
