package headcache

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/enbu-net/enbu/pkg/storage"
	"github.com/enbu-net/enbu/pkg/storage/local"
	"github.com/enbu-net/enbu/pkg/storage/storagetest"
	"github.com/opencontainers/go-digest"
)

// countingLocal counts the heads fetched from a local store, by kind.
type countingLocal struct {
	storage.Store
	mu    sync.Mutex
	heads map[storage.Kind]int
}

func newCountingLocal(t *testing.T) *countingLocal {
	t.Helper()
	return &countingLocal{Store: local.New(t.TempDir()), heads: map[storage.Kind]int{}}
}

func (c *countingLocal) FetchHead(ctx context.Context, kind storage.Kind, scope string, rev digest.Digest) ([]byte, error) {
	c.mu.Lock()
	c.heads[kind]++
	c.mu.Unlock()
	return c.Store.FetchHead(ctx, kind, scope, rev)
}

func publishControls(t *testing.T, s storage.Store, from, n int) []digest.Digest {
	t.Helper()
	var out []digest.Digest
	for i := from; i < from+n; i++ {
		o := storagetest.Object(storage.KindControl, "", fmt.Sprintf("control %d", i), "")
		o.Payload = nil
		if err := s.Publish(context.Background(), o); err != nil {
			t.Fatal(err)
		}
		out = append(out, o.Rev)
	}
	return out
}

// readAll lists the Controls through a new head cache in dir, fetches every
// head, and returns the cache.
func readAll(t *testing.T, s storage.Store, dir string) *headCache {
	t.Helper()
	ctx := context.Background()
	c := Wrap(s, dir, NewMemory()).(*headCache)
	revs, err := c.Discover(ctx, storage.KindControl, "")
	if err != nil {
		t.Fatal(err)
	}
	for _, rev := range revs {
		head, err := c.FetchHead(ctx, storage.KindControl, "", rev)
		if err != nil || digest.SHA384.FromBytes(head) != rev {
			t.Fatalf("head of %s: %v", rev, err)
		}
	}
	return c
}

// packCount is how many packs storage lists in scope.
func packCount(t *testing.T, s storage.Store, scope string) int {
	t.Helper()
	revs, err := s.Discover(context.Background(), storage.KindPack, scope)
	if err != nil {
		t.Fatal(err)
	}
	return len(revs)
}

// A device that fetched many heads one by one packs them, and the next
// device that has not seen them reads them from the pack.
func TestPacksServeHeadsTheNextDeviceLacks(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s := newCountingLocal(t)
	publishControls(t, s, 0, 100)
	first := readAll(t, s, t.TempDir())
	if s.heads[storage.KindControl] != 100 {
		t.Fatalf("first device fetched %d heads", s.heads[storage.KindControl])
	}
	if err := MaintainPacks(ctx, first); err != nil {
		t.Fatal(err)
	}
	if p, err := storage.LoadPacks(ctx, s.Store, ""); packCount(t, s.Store, "") != 1 || err != nil || p.Total() != 100 || p.Depth() != 1 {
		t.Fatalf("packs = %+v %v", p, err)
	}
	clear(s.heads)
	second := readAll(t, s, t.TempDir())
	if s.heads[storage.KindControl] != packAfterMisses || s.heads[storage.KindPack] != 1 {
		t.Fatalf("second device fetched %v", s.heads)
	}
	// Having packed nothing one by one, it adds no pack.
	if err := MaintainPacks(ctx, second); err != nil {
		t.Fatal(err)
	}
	if n := packCount(t, s.Store, ""); n != 1 {
		t.Fatalf("%d packs", n)
	}
}

// A writer adds a pack of only what the chain lacks, on top of it, until the
// chain is storage.MaxPackDepth long; then it packs everything again.
func TestPacksExtendTheChainThenStartOver(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s := newCountingLocal(t)
	n := 0
	for round := range storage.MaxPackDepth + 1 {
		publishControls(t, s, n, minPackHeads)
		n += minPackHeads
		if err := MaintainPacks(ctx, readAll(t, s, t.TempDir())); err != nil {
			t.Fatal(err)
		}
		c := Wrap(s, t.TempDir(), NewMemory()).(*headCache)
		p, err := storage.LoadPacks(ctx, c, "")
		if err != nil || p == nil || p.Total() != uint64(n) {
			t.Fatalf("round %d: chain %+v %v", round, p, err)
		}
		want := round + 1
		if round == storage.MaxPackDepth {
			want = 1
		}
		if p.Depth() != want {
			t.Fatalf("round %d: depth %d, want %d", round, p.Depth(), want)
		}
	}
}

// A pack never answers for a revision the listing does not show.
func TestPacksCarryNoAuthority(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s := newCountingLocal(t)
	// Enough heads that the second read still misses packAfterMisses of
	// them after the deletion, so it loads the pack.
	revs := publishControls(t, s, 0, minPackHeads+packAfterMisses+1)
	if err := MaintainPacks(ctx, readAll(t, s, t.TempDir())); err != nil {
		t.Fatal(err)
	}
	if err := s.Delete(ctx, storage.KindControl, "", revs[0]); err != nil {
		t.Fatal(err)
	}
	packs := s.heads[storage.KindPack]
	c := readAll(t, s, t.TempDir())
	if s.heads[storage.KindPack] == packs {
		t.Fatal("the read loaded no pack, so it tested nothing")
	}
	if _, err := c.FetchHead(ctx, storage.KindControl, "", revs[0]); err == nil {
		t.Fatal("a pack brought back a deleted head")
	}
}

// The heads of one operation are fetched concurrently and through several
// stores over one cache directory: the pack chain is read once.
func TestPacksLoadOncePerDirectory(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s := newCountingLocal(t)
	publishControls(t, s, 0, minPackHeads+packAfterMisses)
	if err := MaintainPacks(ctx, readAll(t, s, t.TempDir())); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	var payloads atomic.Int32
	counted := &payloadCounter{Store: s, n: &payloads}
	first := Wrap(counted, dir, NewMemory())
	revs, err := first.Discover(ctx, storage.KindControl, "")
	if err != nil {
		t.Fatal(err)
	}
	// Warm up past packAfterMisses, then fetch the rest at once.
	for _, rev := range revs[:packAfterMisses] {
		if _, err := first.FetchHead(ctx, storage.KindControl, "", rev); err != nil {
			t.Fatal(err)
		}
	}
	var wg sync.WaitGroup
	for _, rev := range revs[packAfterMisses : len(revs)/2] {
		wg.Go(func() {
			if _, err := first.FetchHead(ctx, storage.KindControl, "", rev); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	if payloads.Load() != 1 {
		t.Fatalf("concurrent fetches read %d pack payloads", payloads.Load())
	}
	// A second store over the same directory reads the rest from the heads
	// the first kept on disk from the chain.
	clear(s.heads)
	second := Wrap(counted, dir, NewMemory())
	if _, err := second.Discover(ctx, storage.KindControl, ""); err != nil {
		t.Fatal(err)
	}
	for _, rev := range revs[len(revs)/2:] {
		if _, err := second.FetchHead(ctx, storage.KindControl, "", rev); err != nil {
			t.Fatal(err)
		}
	}
	if payloads.Load() != 1 || s.heads[storage.KindControl] != 0 || s.heads[storage.KindPack] != 0 {
		t.Fatalf("second store read %d payloads, fetched %v", payloads.Load(), s.heads)
	}
}

type payloadCounter struct {
	storage.Store
	n *atomic.Int32
}

func (p *payloadCounter) OpenPayload(ctx context.Context, kind storage.Kind, scope string, rev digest.Digest) (io.ReadCloser, error) {
	if kind == storage.KindPack {
		p.n.Add(1)
	}
	return p.Store.OpenPayload(ctx, kind, scope, rev)
}

// A pack's heads go to disk only when a listing shows them: a pack naming
// heads storage does not list writes no file for them.
func TestPacksKeepOnlyListedHeads(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s := newCountingLocal(t)
	revs := publishControls(t, s, 0, minPackHeads+packAfterMisses)
	var entries []storage.PackEntry
	for _, rev := range revs {
		head, err := s.FetchHead(ctx, storage.KindControl, "", rev)
		if err != nil {
			t.Fatal(err)
		}
		entries = append(entries, storage.PackEntry{Kind: storage.KindControl, Rev: rev, Head: head})
	}
	stray := []byte("control nobody listed")
	entries = append(entries, storage.PackEntry{Kind: storage.KindControl, Rev: digest.SHA384.FromBytes(stray), Head: stray})
	if _, err := storage.PublishPack(ctx, s.Store, "", nil, entries); err != nil {
		t.Fatal(err)
	}
	clear(s.heads)
	dir := t.TempDir()
	readAll(t, s, dir)
	if s.heads[storage.KindPack] != 1 {
		t.Fatalf("pack not loaded: %v", s.heads)
	}
	if _, err := os.Stat(filepath.Join(dir, digest.SHA384.FromBytes(stray).Encoded())); !os.IsNotExist(err) {
		t.Fatalf("unlisted head written: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, revs[len(revs)-1].Encoded())); err != nil {
		t.Fatalf("listed head not kept: %v", err)
	}
}
