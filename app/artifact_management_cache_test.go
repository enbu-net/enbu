package app

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/enbu-net/enbu/pkg/storage"
	"github.com/enbu-net/enbu/pkg/storage/storagetest"
	"github.com/opencontainers/go-digest"
)

// graphFake answers a dependency only after a root that published it was
// read in this operation, as an OCI registry does, and counts requests.
// Each operation has its own index; the counts are shared.
type graphFake struct {
	storage.Store
	*graphCounts
	mu      sync.Mutex
	indexed map[digest.Digest]bool
}

type graphCounts struct {
	mu      sync.Mutex
	owner   map[digest.Digest]digest.Digest // dependency -> root
	reads   map[digest.Digest]int
	indexes int
}

func newGraphFake() *graphFake {
	counts := &graphCounts{owner: map[digest.Digest]digest.Digest{}, reads: map[digest.Digest]int{}}
	return &graphFake{Store: storagetest.NewMemory(), graphCounts: counts, indexed: map[digest.Digest]bool{}}
}

func (g *graphFake) UsesArtifactGraph() bool { return true }

func (g *graphFake) ForOperation() storage.Store {
	return &graphFake{Store: g.Store, graphCounts: g.graphCounts, indexed: map[digest.Digest]bool{}}
}

func (g *graphFake) FetchHead(ctx context.Context, kind storage.Kind, rev digest.Digest) ([]byte, error) {
	g.graphCounts.mu.Lock()
	g.reads[rev]++
	root, owned := g.owner[rev]
	g.graphCounts.mu.Unlock()
	g.mu.Lock()
	if kind.ArtifactRoot() {
		g.indexed[rev] = true
	}
	hidden := owned && !g.indexed[root]
	g.mu.Unlock()
	if hidden {
		return nil, storage.ErrNotFound
	}
	return g.Store.FetchHead(ctx, kind, rev)
}

func (g *graphFake) IndexArtifactRoot(_ context.Context, _ storage.Kind, rev digest.Digest) error {
	g.graphCounts.mu.Lock()
	g.indexes++
	g.graphCounts.mu.Unlock()
	g.mu.Lock()
	g.indexed[rev] = true
	g.mu.Unlock()
	return nil
}

func object(t *testing.T, s storage.Store, kind storage.Kind, body string) digest.Digest {
	t.Helper()
	head := []byte(body)
	rev := storage.Sum(head)
	if err := s.Publish(t.Context(), storage.Object{Kind: kind, Rev: rev, Head: head}); err != nil {
		t.Fatal(err)
	}
	return rev
}

func TestManagementCacheServesSignedFramesOnly(t *testing.T) {
	t.Parallel()
	ctx, dir := t.Context(), t.TempDir()
	remote := newGraphFake()
	control := object(t, remote, storage.ArtifactControl, "control")
	commit := object(t, remote, storage.ArtifactCommit, "commit")
	for range 3 {
		s := withManagementCache(storage.Operation(remote), dir)
		for _, ref := range []struct {
			kind storage.Kind
			rev  digest.Digest
		}{{storage.ArtifactControl, control}, {storage.ArtifactCommit, commit}} {
			if _, err := s.FetchHead(ctx, ref.kind, ref.rev); err != nil {
				t.Fatal(err)
			}
		}
	}
	if remote.reads[control] != 1 || remote.reads[commit] != 3 {
		t.Fatalf("remote reads: Control %d (want 1), Commit %d (want 3)", remote.reads[control], remote.reads[commit])
	}
	// A damaged cached frame is read from the backend again.
	name, err := storage.Name(storage.ArtifactControl, control)
	if err != nil {
		t.Fatal(err)
	}
	matches, err := filepath.Glob(filepath.Join(dir, "metadata", "*", name))
	if err != nil || len(matches) != 1 {
		t.Fatalf("cached frame not found: %v %v", matches, err)
	}
	if err := os.WriteFile(matches[0], []byte("tampered"), 0o600); err != nil {
		t.Fatal(err)
	}
	raw, err := withManagementCache(remote, dir).FetchHead(ctx, storage.ArtifactControl, control)
	if err != nil || string(raw) != "control" || remote.reads[control] != 2 {
		t.Fatalf("damaged cache: %q %v, %d reads", raw, err, remote.reads[control])
	}
}

// A dependency of a Control answered from the cache is located by reading
// that Control's manifest, and the next operation goes straight to it.
func TestManagementCacheLocatesDependencies(t *testing.T) {
	t.Parallel()
	ctx, dir := t.Context(), t.TempDir()
	remote := newGraphFake()
	old := object(t, remote, storage.ArtifactControl, "old")
	head := object(t, remote, storage.ArtifactControl, "head")
	checkpoint := object(t, remote, storage.ArtifactCheckpoint, "checkpoint")
	remote.owner[checkpoint] = old
	warm := withManagementCache(storage.Operation(remote), dir)
	for _, c := range []digest.Digest{head, old} {
		if _, err := warm.FetchHead(ctx, storage.ArtifactControl, c); err != nil {
			t.Fatal(err)
		}
	}
	for want, label := range []string{"walks the served roots", "uses the hint"} {
		s := withManagementCache(storage.Operation(remote), dir)
		for _, c := range []digest.Digest{head, old} {
			if _, err := s.FetchHead(ctx, storage.ArtifactControl, c); err != nil {
				t.Fatal(err)
			}
		}
		remote.indexes = 0
		raw, err := s.FetchHead(ctx, storage.ArtifactCheckpoint, checkpoint)
		if err != nil || string(raw) != "checkpoint" || remote.indexes != 2-want {
			t.Fatalf("%s: %q %v after %d manifest reads", label, raw, err, remote.indexes)
		}
	}
	missing := storage.Sum([]byte("nowhere"))
	remote.owner[missing] = storage.Sum([]byte("gone"))
	if _, err := withManagementCache(storage.Operation(remote), dir).FetchHead(ctx, storage.ArtifactCheckpoint, missing); !errors.Is(err, storage.ErrNotFound) {
		t.Fatalf("missing dependency: %v", err)
	}
}

func TestManagementCachePrefetchesListedControls(t *testing.T) {
	t.Parallel()
	ctx, dir := t.Context(), t.TempDir()
	remote := newGraphFake()
	var ids []digest.Digest
	for _, body := range []string{"a", "b", "c", "d", "e", "f", "g", "h", "i", "j"} {
		ids = append(ids, object(t, remote, storage.ArtifactControl, body))
	}
	if _, err := withManagementCache(remote, dir).FetchHead(ctx, storage.ArtifactControl, ids[0]); err != nil {
		t.Fatal(err)
	}
	s := withManagementCache(storage.Operation(remote), dir)
	listed, err := s.Discover(ctx, storage.ArtifactControl)
	if err != nil || len(listed) != len(ids) {
		t.Fatalf("listing: %v", err)
	}
	for _, id := range ids {
		if _, err := s.FetchHead(ctx, storage.ArtifactControl, id); err != nil {
			t.Fatal(err)
		}
		if remote.reads[id] != 1 {
			t.Fatalf("%s read %d times, want once", id, remote.reads[id])
		}
	}
}

func TestManagementCacheForwardsStoreCapabilities(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	remote := newGraphFake()
	s := withManagementCache(remote, dir)
	if !storage.ArtifactGraph(s) || storage.CanDelete(s) != storage.CanDelete(remote) {
		t.Fatal("graph or delete capability lost")
	}
	again := withManagementCache(storage.Operation(s), dir)
	inner, ok := again.(*managementCache)
	if !ok || inner.dir != dir {
		t.Fatal("rewrapping must not stack caches")
	}
	if _, stacked := inner.Store.(*managementCache); stacked {
		t.Fatal("cache wraps a cache")
	}
	present, err := storage.Present(t.Context(), s, storage.ArtifactControl, storage.Sum([]byte("absent")))
	if err != nil || present {
		t.Fatalf("present: %v %v", present, err)
	}
}

// A cached Control fetched again before any remote read is listed once
// among the roots a dependency search walks.
func TestManagementCacheListsServedRootsOnce(t *testing.T) {
	t.Parallel()
	ctx, dir := t.Context(), t.TempDir()
	remote := newGraphFake()
	id := object(t, remote, storage.ArtifactControl, "root")
	if _, err := withManagementCache(remote, dir).FetchHead(ctx, storage.ArtifactControl, id); err != nil {
		t.Fatal(err)
	}
	s, ok := withManagementCache(storage.Operation(remote), dir).(*managementCache)
	if !ok {
		t.Fatal("not a management cache")
	}
	for range 3 {
		if _, err := s.FetchHead(ctx, storage.ArtifactControl, id); err != nil {
			t.Fatal(err)
		}
	}
	if len(s.served) != 1 {
		t.Fatalf("served %v, want the root once", s.served)
	}
}

// A cancelled listing queues no downloads.
func TestManagementCachePrefetchStopsOnCancel(t *testing.T) {
	t.Parallel()
	remote := newGraphFake()
	for _, body := range []string{"a", "b", "c"} {
		object(t, remote, storage.ArtifactControl, body)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	s := withManagementCache(storage.Operation(remote), t.TempDir())
	if _, err := s.Discover(ctx, storage.ArtifactControl); err != nil && !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	remote.graphCounts.mu.Lock()
	defer remote.graphCounts.mu.Unlock()
	if len(remote.reads) != 0 {
		t.Fatalf("cancelled listing downloaded %v", remote.reads)
	}
}

// A Control the repository reused from memory, without fetching it, still
// locates its dependencies (a retried publication on a fresh store).
func TestManagementCacheLocatesThroughNotedRoots(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	remote := newGraphFake()
	root := object(t, remote, storage.ArtifactControl, "published")
	checkpoint := object(t, remote, storage.ArtifactCheckpoint, "checkpoint")
	remote.owner[checkpoint] = root
	s := withManagementCache(storage.Operation(remote), t.TempDir())
	if _, err := s.FetchHead(ctx, storage.ArtifactCheckpoint, checkpoint); !errors.Is(err, storage.ErrNotFound) {
		t.Fatalf("found without a root: %v", err)
	}
	storage.NoteArtifactRoot(s, storage.ArtifactControl, root)
	raw, err := s.FetchHead(ctx, storage.ArtifactCheckpoint, checkpoint)
	if err != nil || string(raw) != "checkpoint" {
		t.Fatalf("noted root: %q %v", raw, err)
	}
	remote.graphCounts.mu.Lock()
	defer remote.graphCounts.mu.Unlock()
	if remote.reads[root] != 0 {
		t.Fatalf("root fetched %d times, want manifest only", remote.reads[root])
	}
}

// A Control published here leaves hints for the dependencies published with
// it, so the next operation reads that root's manifest first, however much
// history it reuses.
func TestManagementCacheHintsPublishedDependencies(t *testing.T) {
	t.Parallel()
	ctx, dir := t.Context(), t.TempDir()
	remote := newGraphFake()
	old := object(t, remote, storage.ArtifactControl, "old")
	s := withManagementCache(storage.Operation(remote), dir)
	checkpoint := object(t, s, storage.ArtifactCheckpoint, "checkpoint")
	root := object(t, s, storage.ArtifactControl, "new")
	remote.owner[checkpoint] = root
	next := withManagementCache(storage.Operation(remote), dir)
	storage.NoteArtifactRoot(next, storage.ArtifactControl, old)
	remote.indexes = 0
	raw, err := next.FetchHead(ctx, storage.ArtifactCheckpoint, checkpoint)
	if err != nil || string(raw) != "checkpoint" || remote.indexes != 1 {
		t.Fatalf("%q %v after %d manifest reads, want 1", raw, err, remote.indexes)
	}
}

// Besides counting one manifest lookup, require two actual layer reads to
// overlap. A lock around the whole locator would deadlock at that barrier.
type parallelGraphFake struct {
	*graphFake
	barrierMu sync.Mutex
	misses    int
	layers    int
	allMissed chan struct{}
	overlap   chan struct{}
}

func (g *parallelGraphFake) FetchHead(ctx context.Context, kind storage.Kind, rev digest.Digest) ([]byte, error) {
	raw, err := g.graphFake.FetchHead(ctx, kind, rev)
	if kind != storage.ArtifactPage {
		return raw, err
	}
	g.barrierMu.Lock()
	var barrier <-chan struct{}
	switch {
	case errors.Is(err, storage.ErrNotFound):
		g.misses++
		if g.misses == 2 {
			close(g.allMissed)
		}
		barrier = g.allMissed
	case err == nil:
		g.layers++
		if g.layers == 2 {
			close(g.overlap)
		}
		barrier = g.overlap
	}
	g.barrierMu.Unlock()
	if barrier != nil {
		select {
		case <-barrier:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	return raw, err
}

func TestManagementCacheConcurrentLocatorMisses(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	dir := t.TempDir()
	remote := newGraphFake()
	root := object(t, remote, storage.ArtifactControl, "root")
	pageA := object(t, remote, storage.ArtifactPage, "page A")
	pageB := object(t, remote, storage.ArtifactPage, "page B")
	remote.owner[pageA], remote.owner[pageB] = root, root
	warm := withManagementCache(storage.Operation(remote), dir)
	if _, err := warm.FetchHead(ctx, storage.ArtifactControl, root); err != nil {
		t.Fatal(err)
	}
	graph := &parallelGraphFake{graphFake: remote.ForOperation().(*graphFake), allMissed: make(chan struct{}), overlap: make(chan struct{})}
	fresh := withManagementCache(graph, dir)
	if _, err := fresh.FetchHead(ctx, storage.ArtifactControl, root); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for _, ref := range []digest.Digest{pageA, pageB} {
		wg.Go(func() {
			raw, err := fresh.FetchHead(ctx, storage.ArtifactPage, ref)
			if err != nil || storage.Sum(raw) != ref {
				t.Errorf("page %s: %v", ref, err)
			}
		})
	}
	wg.Wait()
	if graph.indexes != 1 || graph.layers != 2 || graph.misses != 2 {
		t.Fatalf("manifest indexes %d, layer reads %d, misses %d", graph.indexes, graph.layers, graph.misses)
	}
}
