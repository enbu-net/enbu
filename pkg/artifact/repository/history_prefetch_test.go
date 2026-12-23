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
	kind     storage.Kind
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
	target := s.kind
	if target == "" {
		target = storage.ArtifactCommit
	}
	if kind != target {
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

// Only ciphertext for verified and authorized historical entries is fetched
// in parallel. The payload barrier requires both GETs before either returns.
func TestHistoryPrefetchPayloads(t *testing.T) {
	t.Parallel()
	store := storagetest.NewMemory()
	w, id, device, identity := historyFixture(t, store, 4)
	want, err := w.history(t.Context(), id, device, identity, false)
	if err != nil || len(want) != 4 {
		t.Fatal(want, err)
	}
	versions, err := w.register.Versions(id)
	if err != nil || len(versions) != 4 {
		t.Fatal(versions, err)
	}
	var payloads [3]digest.Digest
	for i, v := range versions[1:] {
		_, header, err := w.verifiedHeader(t.Context(), store, v.Commit)
		if err != nil {
			t.Fatal(err)
		}
		payloads[i] = address(header.Payload)
	}
	probe := &historyProbeStore{Store: store, kind: storage.ArtifactChanges, parallel: true, gate: make(chan struct{}), pair: [2]digest.Digest{payloads[1], payloads[2]}}
	w.repo.Store = probe
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	got, err := w.History(ctx, id, device, identity)
	if err != nil || !slices.Equal(got, want) || probe.peak.Load() != 2 || probe.reads.Load() != 3 {
		t.Fatal(got, err, probe.peak.Load(), probe.reads.Load())
	}
	probe.missing = payloads[1]
	got, err = w.History(ctx, id, device, identity)
	if err != nil || !slices.Equal(got, []HistoryEntry{want[0], want[1], want[3]}) {
		t.Fatal("missing payload should omit only its own row", got, err)
	}
	probe.missing = ""
	probe.fail = payloads[1]
	if got, err := w.History(ctx, id, device, identity); got != nil || !errors.Is(err, storage.ErrCorrupt) {
		t.Fatal("expected integrity error, not partial history", got, err)
	}
}

// Listing after a membership cut must not fetch the historical ciphertexts
// until an earlier epoch has been explicitly granted to the joining device.
func TestHistoryPrefetchOnlyAuthorizedPayloads(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	store := storagetest.NewMemory()
	founder, key, signer := cutDevice(t, 1)
	joiner, joinKey, _ := cutDevice(t, 2)
	id := artifact.ID{7}
	repo, err := Initialize(ctx, store, artifact.ID{1}, artifact.ID{2}, signer, founder.Recipient)
	if err != nil {
		t.Fatal(err)
	}
	w := cutWorkspace(t, ctx, repo, founder.Device, key.Identity)
	oldKey := w.KeysID()
	var versions []artifact.Version
	add := func() {
		t.Helper()
		change := edit(id[0], inline([]byte{byte(len(versions))}))
		if len(versions) > 0 {
			change.Observed = append(change.Observed, versions[len(versions)-1])
		}
		commit, err := w.StageEdit(ctx, store, signer, []artifact.Change{change})
		if err != nil {
			t.Fatal(err)
		}
		versions = append(versions, artifact.Version{Artifact: id, Commit: commit})
		w = cutWorkspace(t, ctx, repo, founder.Device, key.Identity)
	}
	add()
	add()
	add()
	if _, err := w.Admit(ctx, signer, key.Identity, &joiner); err != nil {
		t.Fatal(err)
	}
	w = cutWorkspace(t, ctx, repo, founder.Device, key.Identity)
	add()
	joined := cutWorkspace(t, ctx, repo, joiner.Device, joinKey.Identity)
	var oldReads atomic.Int32
	keys := storagetest.Wrap(store, storagetest.Hooks{
		FetchHead: func(ctx context.Context, next storage.Store, kind storage.Kind, rev digest.Digest) ([]byte, error) {
			if kind == storage.ArtifactKeys && rev == address(oldKey) {
				oldReads.Add(1)
			}
			return next.FetchHead(ctx, kind, rev)
		},
	})
	probe := &historyProbeStore{Store: keys, kind: storage.ArtifactChanges, parallel: true}
	repo.Store = probe
	got, err := joined.History(ctx, id, joiner.Device, joinKey.Identity)
	if err != nil || len(got) != 1 || got[0].Commit != versions[3].Commit || probe.reads.Load() != 0 || oldReads.Load() != 1 {
		t.Fatal(got, err, probe.reads.Load(), oldReads.Load())
	}
	repo.Store = store
	if _, err := w.GrantEarlierEpoch(ctx, signer, key.Identity, joiner.Device, oldKey); err != nil {
		t.Fatal(err)
	}
	joined = cutWorkspace(t, ctx, repo, joiner.Device, joinKey.Identity)
	repo.Store = probe
	got, err = joined.History(ctx, id, joiner.Device, joinKey.Identity)
	if err != nil || len(got) != 4 || probe.reads.Load() != 3 || oldReads.Load() != 2 {
		t.Fatal(got, err, probe.reads.Load(), oldReads.Load())
	}
}

// A failed payload in the current epoch must not open a different epoch
// merely because its header was prefetched in the same pair.
func TestHistoryPrefetchDoesNotOpenLaterEpochAfterFailure(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	store := storagetest.NewMemory()
	founder, key, signer := cutDevice(t, 1)
	joiner, _, _ := cutDevice(t, 2)
	id := artifact.ID{7}
	repo, err := Initialize(ctx, store, artifact.ID{1}, artifact.ID{2}, signer, founder.Recipient)
	if err != nil {
		t.Fatal(err)
	}
	w := cutWorkspace(t, ctx, repo, founder.Device, key.Identity)
	oldKey := w.KeysID()
	var versions []artifact.Version
	for i := range 6 {
		if i == 3 {
			if _, err := w.Admit(ctx, signer, key.Identity, &joiner); err != nil {
				t.Fatal(err)
			}
			w = cutWorkspace(t, ctx, repo, founder.Device, key.Identity)
		}
		change := edit(id[0], inline([]byte{byte(i)}))
		if i > 0 {
			change.Observed = append(change.Observed, versions[i-1])
		}
		commit, err := w.StageEdit(ctx, store, signer, []artifact.Change{change})
		if err != nil {
			t.Fatal(err)
		}
		versions = append(versions, artifact.Version{Artifact: id, Commit: commit})
		w = cutWorkspace(t, ctx, repo, founder.Device, key.Identity)
	}
	_, header, err := w.verifiedHeader(ctx, store, versions[3].Commit)
	if err != nil || header.Keys == oldKey {
		t.Fatal(header, err)
	}
	var oldReads atomic.Int32
	broken := storagetest.Wrap(store, storagetest.Hooks{
		FetchHead: func(ctx context.Context, next storage.Store, kind storage.Kind, rev digest.Digest) ([]byte, error) {
			if kind == storage.ArtifactKeys && rev == address(oldKey) {
				oldReads.Add(1)
			}
			if kind == storage.ArtifactChanges && rev == address(header.Payload) {
				return nil, storage.ErrCorrupt
			}
			return next.FetchHead(ctx, kind, rev)
		},
	})
	repo.Store = &historyProbeStore{Store: broken, parallel: true}
	if got, err := w.History(ctx, id, founder.Device, key.Identity); got != nil || !errors.Is(err, storage.ErrCorrupt) || oldReads.Load() != 0 {
		t.Fatal(got, err, oldReads.Load())
	}
}
