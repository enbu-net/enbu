package repository

import (
	"context"
	"errors"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/storage"
	"github.com/enbu-net/enbu/pkg/storage/storagetest"
	"github.com/opencontainers/go-digest"
)

type historyProbeStore struct {
	storage.Store
	parallel bool
	gate     chan struct{}
	once     sync.Once
	pair     [2]digest.Digest
	fail     digest.Digest
	missing  digest.Digest
	active   atomic.Int32
	peak     atomic.Int32
	reads    atomic.Int32
}

func (s *historyProbeStore) PrefersParallelReads() bool { return s.parallel }

func (s *historyProbeStore) FetchHead(ctx context.Context, kind storage.Kind, rev digest.Digest) ([]byte, error) {
	if kind != storage.ArtifactCommit {
		return s.Store.FetchHead(ctx, kind, rev)
	}
	s.reads.Add(1)
	n := s.active.Add(1)
	defer s.active.Add(-1)
	for old := s.peak.Load(); n > old && !s.peak.CompareAndSwap(old, n); old = s.peak.Load() {
	}
	if s.gate != nil && (rev == s.pair[0] || rev == s.pair[1]) {
		if n == 2 {
			s.once.Do(func() { close(s.gate) })
		}
		select {
		case <-s.gate:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	if rev == s.fail {
		return nil, storage.ErrCorrupt
	}
	if rev == s.missing {
		return nil, storage.ErrNotFound
	}
	return s.Store.FetchHead(ctx, kind, rev)
}

func TestHistoryPrefetchPreservesOrderAndIntegrity(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	store := storagetest.NewMemory()
	founder, key, signer := cutDevice(t, 1)
	id := artifact.ID{7}
	repo, err := Initialize(ctx, store, artifact.ID{1}, artifact.ID{2}, signer, founder.Recipient)
	if err != nil {
		t.Fatal(err)
	}
	var versions []artifact.Version
	for i := range 4 {
		w := cutWorkspace(t, ctx, repo, founder.Device, key.Identity)
		v := inline([]byte{byte(i)})
		change := edit(id[0], v)
		if i > 0 {
			change.Observed = append(change.Observed, versions[i-1])
		}
		commit, err := w.StageEdit(ctx, store, signer, []artifact.Change{change})
		if err != nil {
			t.Fatal(err)
		}
		versions = append(versions, artifact.Version{Artifact: id, Commit: commit})
	}
	w := cutWorkspace(t, ctx, repo, founder.Device, key.Identity)
	want, err := w.History(ctx, id, founder.Device, key.Identity)
	if err != nil || len(want) != 4 || want[0].Commit != versions[3].Commit {
		t.Fatal(want, err)
	}
	serial := &historyProbeStore{Store: store}
	repo.Store = serial
	got, err := w.History(ctx, id, founder.Device, key.Identity)
	if err != nil || !slices.Equal(got, want) || serial.peak.Load() != 1 || serial.reads.Load() != 3 {
		t.Fatal(got, err, serial.peak.Load(), serial.reads.Load())
	}
	parallel := &historyProbeStore{Store: store, parallel: true, gate: make(chan struct{}), pair: [2]digest.Digest{address(versions[0].Commit), address(versions[1].Commit)}}
	repo.Store = parallel
	bounded, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	got, err = w.History(bounded, id, founder.Device, key.Identity)
	if err != nil || !slices.Equal(got, want) || parallel.peak.Load() != 2 || parallel.reads.Load() != 3 {
		t.Fatal(got, err, parallel.peak.Load(), parallel.reads.Load())
	}
	parallel.fail = address(versions[0].Commit)
	if got, err := w.History(bounded, id, founder.Device, key.Identity); !errors.Is(err, storage.ErrCorrupt) || got != nil {
		t.Fatal("expected integrity error, not partial history", got, err)
	}
	parallel.fail = ""
	parallel.missing = address(versions[1].Commit)
	got, err = w.History(bounded, id, founder.Device, key.Identity)
	if err != nil || !slices.Equal(got, []HistoryEntry{want[0], want[1], want[3]}) {
		t.Fatal("missing archive should omit only its own row", got, err)
	}
}
