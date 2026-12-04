package storage_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/enbu-net/enbu/pkg/storage"
	"github.com/enbu-net/enbu/pkg/storage/storagetest"
	"github.com/opencontainers/go-digest"
)

type countingStore struct {
	storage.Store
	fetches int
}

func (c *countingStore) FetchHead(ctx context.Context, kind storage.Kind, scope string, rev digest.Digest) ([]byte, error) {
	c.fetches++
	return c.Store.FetchHead(ctx, kind, scope, rev)
}

func publishControl(t *testing.T, s storage.Store, head string) digest.Digest {
	t.Helper()
	o := storage.Object{Kind: storage.KindControl, Rev: digest.SHA384.FromString(head), Head: []byte(head)}
	if err := s.Publish(context.Background(), o); err != nil {
		t.Fatal(err)
	}
	return o.Rev
}

func TestHeadCacheServesListedRevisions(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	mem := storagetest.NewMemory()
	rev := publishControl(t, mem, "control one")
	dir := t.TempDir()

	first := &countingStore{Store: mem}
	if _, err := storage.WithHeadCache(first, dir, storage.NewHeadMemory()).FetchHead(ctx, storage.KindControl, "", rev); err != nil {
		t.Fatal(err)
	}
	if first.fetches != 1 {
		t.Fatalf("fetches = %d, want 1", first.fetches)
	}

	// A later run lists the revision and reads it from the cache.
	later := &countingStore{Store: mem}
	cached := storage.WithHeadCache(later, dir, storage.NewHeadMemory())
	if _, err := cached.Discover(ctx, storage.KindControl, ""); err != nil {
		t.Fatal(err)
	}
	head, err := cached.FetchHead(ctx, storage.KindControl, "", rev)
	if err != nil || string(head) != "control one" {
		t.Fatalf("head = %q, %v", head, err)
	}
	if later.fetches != 0 {
		t.Fatalf("fetches = %d, want 0 for a cached, listed revision", later.fetches)
	}
}

// The cache never shows what storage no longer lists: a revision that was
// deleted elsewhere is asked of storage, which reports it gone.
func TestHeadCacheDoesNotResurrectDeletedRevisions(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	mem := storagetest.NewMemory()
	rev := publishControl(t, mem, "control one")
	dir := t.TempDir()
	if _, err := storage.WithHeadCache(mem, dir, storage.NewHeadMemory()).FetchHead(ctx, storage.KindControl, "", rev); err != nil {
		t.Fatal(err)
	}
	if err := mem.Delete(ctx, storage.KindControl, "", rev); err != nil {
		t.Fatal(err)
	}
	cached := storage.WithHeadCache(mem, dir, storage.NewHeadMemory())
	revs, err := cached.Discover(ctx, storage.KindControl, "")
	if err != nil || len(revs) != 0 {
		t.Fatalf("revs = %v, %v", revs, err)
	}
	if _, err := cached.FetchHead(ctx, storage.KindControl, "", rev); !errors.Is(err, storage.ErrNotFound) {
		t.Fatalf("error = %v, want not found", err)
	}
}

// A damaged file is read, found wrong and replaced by the fetched head.
func TestHeadCacheRefetchesDamagedEntries(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	mem := storagetest.NewMemory()
	rev := publishControl(t, mem, "control damaged on disk")
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, rev.Encoded()), []byte("tampered"), 0o600); err != nil {
		t.Fatal(err)
	}
	counting := &countingStore{Store: mem}
	cached := storage.WithHeadCache(counting, dir, storage.NewHeadMemory())
	if _, err := cached.Discover(ctx, storage.KindControl, ""); err != nil {
		t.Fatal(err)
	}
	head, err := cached.FetchHead(ctx, storage.KindControl, "", rev)
	if err != nil || string(head) != "control damaged on disk" || counting.fetches != 1 {
		t.Fatalf("head = %q, %v, fetches = %d", head, err, counting.fetches)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, rev.Encoded())); string(b) != "control damaged on disk" {
		t.Fatalf("cache file = %q, want the fetched head", b)
	}
}

func TestHeadCacheDeleteRemovesEntry(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	mem := storagetest.NewMemory()
	rev := publishControl(t, mem, "control one")
	dir := t.TempDir()
	cached := storage.WithHeadCache(mem, dir, storage.NewHeadMemory())
	if _, err := cached.FetchHead(ctx, storage.KindControl, "", rev); err != nil {
		t.Fatal(err)
	}
	if err := cached.Delete(ctx, storage.KindControl, "", rev); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, rev.Encoded())); !os.IsNotExist(err) {
		t.Fatalf("cache entry still present: %v", err)
	}
}

func TestHeadCacheRejectsInvalidRefs(t *testing.T) {
	t.Parallel()
	cached := storage.WithHeadCache(storagetest.NewMemory(), t.TempDir(), storage.NewHeadMemory())
	if _, err := cached.FetchHead(context.Background(), storage.KindControl, "", "sha256:../../x"); err == nil {
		t.Fatal("an invalid digest was accepted")
	}
}

func TestHeadCacheKeepsPublishedHeads(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	counting := &countingStore{Store: storagetest.NewMemory()}
	cached := storage.WithHeadCache(counting, t.TempDir(), storage.NewHeadMemory())
	rev := publishControl(t, cached, "control one")
	if _, err := cached.Discover(ctx, storage.KindControl, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := cached.FetchHead(ctx, storage.KindControl, "", rev); err != nil || counting.fetches != 0 {
		t.Fatalf("fetches = %d, %v; want the published head from the cache", counting.fetches, err)
	}
}

func TestHeadCacheRefetchesOversizedEntry(t *testing.T) {
	t.Parallel()
	mem := storagetest.NewMemory()
	rev := publishControl(t, mem, "control oversized on disk")
	dir := t.TempDir()
	file, err := os.Create(filepath.Join(dir, rev.Encoded()))
	if err != nil {
		t.Fatal(err)
	}
	if err := file.Truncate(int64(storage.MaxHeadBytes) + 1); err != nil {
		t.Fatal(err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}
	counting := &countingStore{Store: mem}
	cached := storage.WithHeadCache(counting, dir, storage.NewHeadMemory())
	if _, err := cached.Discover(context.Background(), storage.KindControl, ""); err != nil {
		t.Fatal(err)
	}
	head, err := cached.FetchHead(context.Background(), storage.KindControl, "", rev)
	if err != nil || string(head) != "control oversized on disk" || counting.fetches != 1 {
		t.Fatalf("head = %q, %v, fetches = %d", head, err, counting.fetches)
	}
}

type cannotDelete struct{ storage.Store }

func (cannotDelete) CanDelete() bool { return false }

func TestHeadCachePassesOnWhetherItsStoreCanDelete(t *testing.T) {
	t.Parallel()
	if !storage.CanDelete(storage.WithHeadCache(storagetest.NewMemory(), t.TempDir(), storage.NewHeadMemory())) {
		t.Fatal("a cache over a store that can delete says it cannot")
	}
	if storage.CanDelete(storage.WithHeadCache(cannotDelete{storagetest.NewMemory()}, t.TempDir(), storage.NewHeadMemory())) {
		t.Fatal("a cache over a store that cannot delete says it can")
	}
}

// A cache directory's heads are mirrored in the HeadMemory its caches share,
// only while the file keeps the size and modification time recorded for it, and the listing still decides whether a
// cache answers: a revision its latest listing did not show is fetched from
// storage although memory holds it.
func TestHeadCacheMirrorsItsDirectoryInMemory(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	counting := &countingStore{Store: storagetest.NewMemory()}
	rev := publishControl(t, counting, "control kept in memory")
	memory := storage.NewHeadMemory() // one process
	dir := t.TempDir()
	path := filepath.Join(dir, rev.Encoded())
	first := storage.WithHeadCache(counting, dir, memory)
	if _, err := first.FetchHead(ctx, storage.KindControl, "", rev); err != nil || counting.fetches != 1 {
		t.Fatalf("fetches = %d, %v", counting.fetches, err)
	}
	second := storage.WithHeadCache(counting, dir, memory)
	if _, err := second.FetchHead(ctx, storage.KindControl, "", rev); err != nil || counting.fetches != 2 {
		t.Fatalf("an unlisted revision was answered from memory: fetches = %d, %v", counting.fetches, err)
	}
	// Memory answers, not the file: bytes swapped under the same size and
	// modification time are not read.
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(strings.Repeat("x", int(info.Size()))), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(path, info.ModTime(), info.ModTime()); err != nil {
		t.Fatal(err)
	}
	third := storage.WithHeadCache(counting, dir, memory)
	if _, err := third.Discover(ctx, storage.KindControl, ""); err != nil {
		t.Fatal(err)
	}
	head, err := third.FetchHead(ctx, storage.KindControl, "", rev)
	if err != nil || string(head) != "control kept in memory" || counting.fetches != 2 {
		t.Fatalf("head = %q, %v, fetches = %d; want it from memory", head, err, counting.fetches)
	}
	head[0] = 'X' // a caller changing its copy changes no other
	if again, _ := third.FetchHead(ctx, storage.KindControl, "", rev); string(again) != "control kept in memory" {
		t.Fatalf("memory copy changed: %q", again)
	}
	// A removed file is not answered from memory, so a cold cache reads the
	// same whether or not memory was evicted.
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if _, err := third.FetchHead(ctx, storage.KindControl, "", rev); err != nil || counting.fetches != 3 {
		t.Fatalf("a removed file was answered from memory: fetches = %d, %v", counting.fetches, err)
	}
	// Another directory has nothing in memory.
	other := storage.WithHeadCache(counting, t.TempDir(), memory)
	if _, err := other.Discover(ctx, storage.KindControl, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := other.FetchHead(ctx, storage.KindControl, "", rev); err != nil || counting.fetches != 4 {
		t.Fatalf("another directory answered from memory: fetches = %d, %v", counting.fetches, err)
	}
}

// Removing a cache directory empties its memory mirror too, so a process
// that keeps running sees the cold cache a fresh process would: what it asks
// storage for does not depend on what else the process did before.
func TestHeadCacheForgetsARemovedDirectory(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	counting := &countingStore{Store: storagetest.NewMemory()}
	rev := publishControl(t, counting, "control of a removed directory")
	memory := storage.NewHeadMemory() // one process
	dir := filepath.Join(t.TempDir(), "heads")
	first := storage.WithHeadCache(counting, dir, memory)
	if _, err := first.Discover(ctx, storage.KindControl, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := first.FetchHead(ctx, storage.KindControl, "", rev); err != nil || counting.fetches != 1 {
		t.Fatalf("fetches = %d, %v", counting.fetches, err)
	}
	if err := os.RemoveAll(dir); err != nil {
		t.Fatal(err)
	}
	second := storage.WithHeadCache(counting, dir, memory)
	if _, err := second.Discover(ctx, storage.KindControl, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := second.FetchHead(ctx, storage.KindControl, "", rev); err != nil || counting.fetches != 2 {
		t.Fatalf("a removed directory answered from memory: fetches = %d, %v", counting.fetches, err)
	}
}

// Listed join requests read from the cache, and one a later listing leaves
// out (deleted) is asked of storage again.
func TestHeadCacheServesListedRequests(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	mem := storagetest.NewMemory()
	o := storage.Object{Kind: storage.KindRequest, Scope: storage.RequestScope(1_700_000_000), Rev: digest.SHA384.FromString("request"), Head: []byte("request")}
	if err := mem.Publish(ctx, o); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	if _, err := storage.WithHeadCache(mem, dir, storage.NewHeadMemory()).FetchHead(ctx, o.Kind, o.Scope, o.Rev); err != nil {
		t.Fatal(err)
	}
	counted := &countingStore{Store: mem}
	cached := storage.WithHeadCache(counted, dir, storage.NewHeadMemory())
	if refs, err := cached.DiscoverRequests(ctx); err != nil || len(refs) != 1 {
		t.Fatalf("refs = %v, %v", refs, err)
	}
	if _, err := cached.FetchHead(ctx, o.Kind, o.Scope, o.Rev); err != nil || counted.fetches != 0 {
		t.Fatalf("a listed request was fetched %d times: %v", counted.fetches, err)
	}
	if err := mem.Delete(ctx, o.Kind, o.Scope, o.Rev); err != nil {
		t.Fatal(err)
	}
	if refs, err := cached.DiscoverRequests(ctx); err != nil || len(refs) != 0 {
		t.Fatalf("refs after deleting = %v, %v", refs, err)
	}
	if _, err := cached.FetchHead(ctx, o.Kind, o.Scope, o.Rev); !errors.Is(err, storage.ErrNotFound) {
		t.Fatalf("a deleted request: %v", err)
	}
}
