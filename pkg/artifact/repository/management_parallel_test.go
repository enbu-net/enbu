package repository

import (
	"bytes"
	"context"
	"crypto/sha512"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/storage"
	"github.com/enbu-net/enbu/pkg/storage/storagetest"
	"github.com/opencontainers/go-digest"
)

func TestManagementPagesReadConcurrentlyInTableOrder(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(WithManagementReads(t.Context()), 5*time.Second)
	defer cancel()
	frame := make([]byte, 4*artifact.MaxFrameBytes+17)
	for i := range frame {
		frame[i] = byte(i/artifact.MaxFrameBytes + 1)
	}
	id := sha512.Sum384(statementRoot(frame))
	store := storagetest.NewMemory()
	if err := publishManagement(ctx, store, storage.ArtifactControl, id, frame); err != nil {
		t.Fatal(err)
	}
	first := storage.Sum(frame[:artifact.MaxFrameBytes])
	ready := make(chan struct{})
	var once sync.Once
	var parallel atomic.Int64
	var reads atomic.Int64
	wrapped := storagetest.Wrap(store, storagetest.Hooks{
		FetchHead: func(ctx context.Context, next storage.Store, kind storage.Kind, rev digest.Digest) ([]byte, error) {
			if kind == storage.ArtifactPage {
				reads.Add(1)
				if rev != first {
					if parallel.Add(1) >= 2 {
						once.Do(func() { close(ready) })
					}
					defer parallel.Add(-1)
					select {
					case <-ready:
					case <-ctx.Done():
						return nil, ctx.Err()
					}
				}
			}
			return next.FetchHead(ctx, kind, rev)
		},
	})
	got, err := fetchManagement(ctx, wrapped, storage.ArtifactControl, id)
	if err != nil || !bytes.Equal(got, frame) || reads.Load() != 5 {
		t.Fatalf("pages did not produce the original ordered frame: reads=%d, err=%v", reads.Load(), err)
	}
	// Failing an addressed page must not leave an assembled frame in a
	// fresh operation, even when other pages have already returned.
	bad := storage.Sum(frame[2*artifact.MaxFrameBytes : 3*artifact.MaxFrameBytes])
	failing := storagetest.Wrap(store, storagetest.Hooks{
		FetchHead: func(ctx context.Context, next storage.Store, kind storage.Kind, rev digest.Digest) ([]byte, error) {
			raw, err := next.FetchHead(ctx, kind, rev)
			if err == nil && kind == storage.ArtifactPage && rev == bad {
				raw[0] ^= 1
			}
			return raw, err
		},
	})
	fresh := WithManagementReads(ctx)
	if _, err := fetchManagement(fresh, failing, storage.ArtifactControl, id); !errors.Is(err, storage.ErrCorrupt) {
		t.Fatalf("tampered page was not rejected: %v", err)
	}
	if got, err := fetchManagement(fresh, store, storage.ArtifactControl, id); err != nil || !bytes.Equal(got, frame) {
		t.Fatal("failed partial result was cached", err)
	}
}
