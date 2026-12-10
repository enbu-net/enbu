package headcache

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"github.com/enbu-net/enbu/pkg/fsutil"
	"github.com/enbu-net/enbu/pkg/storage"
	"github.com/opencontainers/go-digest"
)

// headCache keeps the heads it fetched in a local directory. A head is named by
// its digest and never changes, so a cached copy that still matches its digest
// is the same object storage holds; the cache needs no trust and no expiry.
//
// It only answers for revisions that the latest listing of their scope showed.
// What storage shows is still decided by storage: a revision the latest
// listing omitted, or never showed, is fetched from the backend. A revision
// deleted after that listing is still answered until the next one omits it.
type headCache struct {
	storage.Store
	dir string
	mem *Memory

	mu     sync.Mutex
	listed map[listing]map[digest.Digest]bool
	// packs holds, per pack scope, the pack chain this cache loaded, or nil
	// once it looked and found none that loads.
	packs map[string]*storage.Packs
	// skipped holds, per pack scope, the listing generation at which its
	// listings lacked too few heads to load packs for; a new listing counts
	// again.
	skipped map[string]int
	gen     int // listings so far
	// misses counts, per pack scope, the heads this cache fetched one by one.
	misses map[string]int
	// packMu lets one fetch at a time look for a pack.
	packMu sync.Mutex
}

type listing struct {
	kind  storage.Kind
	scope string
}

// WithHeadCache returns s with its heads cached under dir, and mirrored in
// mem when it is not nil. Payloads are not cached: they are read only for the
// few revisions whose content is used.
func Wrap(s storage.Store, dir string, mem *Memory) storage.Store {
	return &headCache{Store: s, dir: dir, mem: mem, listed: map[listing]map[digest.Digest]bool{}, packs: map[string]*storage.Packs{}, misses: map[string]int{}, skipped: map[string]int{}}
}

func (c *headCache) CanDelete() bool { return storage.CanDelete(c.Store) }

func (c *headCache) path(rev digest.Digest) string {
	// The digest was validated, so its hex form is a safe file name.
	return filepath.Join(c.dir, rev.Encoded())
}

func (c *headCache) Discover(ctx context.Context, kind storage.Kind, scope string) ([]digest.Digest, error) {
	revs, err := c.Store.Discover(ctx, kind, scope)
	if err != nil {
		return nil, err
	}
	set := make(map[digest.Digest]bool, len(revs))
	for _, r := range revs {
		set[r] = true
	}
	c.mu.Lock()
	c.listed[listing{kind, scope}] = set
	c.gen++
	c.mu.Unlock()
	return revs, nil
}

// DiscoverRequests lists the newest join requests and remembers them, as
// Discover remembers what it lists, so reading them again reads the cache.
// Each scope a listing leaves out is forgotten: it was deleted, or fell out
// of the newest.
func (c *headCache) DiscoverRequests(ctx context.Context) ([]storage.RequestRef, error) {
	refs, err := c.Store.DiscoverRequests(ctx)
	if err != nil {
		return nil, err
	}
	c.mu.Lock()
	for l := range c.listed {
		if l.kind == storage.KindRequest {
			delete(c.listed, l)
		}
	}
	for _, r := range refs {
		l := listing{storage.KindRequest, r.Scope}
		if c.listed[l] == nil {
			c.listed[l] = map[digest.Digest]bool{}
		}
		c.listed[l][r.Rev] = true
	}
	c.gen++
	c.mu.Unlock()
	return refs, nil
}

func (c *headCache) wasListed(kind storage.Kind, scope string, rev digest.Digest) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.listed[listing{kind, scope}][rev]
}

func (c *headCache) FetchHead(ctx context.Context, kind storage.Kind, scope string, rev digest.Digest) ([]byte, error) {
	if err := storage.ValidateRef(kind, scope, rev); err != nil {
		return nil, err
	}
	if c.wasListed(kind, scope, rev) {
		if head, ok := c.read(rev); ok {
			return head, nil
		}
		if p := c.packFor(ctx, kind, scope); p != nil {
			if e, ok := p.Entry(rev); ok {
				c.write(rev, e.Head)
				return slices.Clone(e.Head), nil
			}
		}
	}
	head, err := c.Store.FetchHead(ctx, kind, scope, rev)
	if err != nil {
		return nil, err
	}
	if ps, ok := packScope(kind, scope); ok {
		c.mu.Lock()
		c.misses[ps]++
		c.mu.Unlock()
	}
	c.write(rev, head)
	return head, nil
}

// Memory mirrors in memory the heads read from or written to cache
// directories, so an operation that walks every Control and key bundle does
// not read a file for each one again. Whoever owns it (the App) shares it
// between the caches it opens. It is keyed by directory and answers only
// while the file it mirrors is still there unchanged (same size and
// modification time), so it answers exactly what that directory would: a
// removed or damaged file is never answered from memory, and whether an entry
// was evicted never changes what a read returns or fetches. A nil Memory
// remembers nothing.
type Memory struct {
	mu    sync.Mutex
	heads map[memoryKey]memoryHead
	bytes int
}

func NewMemory() *Memory {
	return &Memory{heads: map[memoryKey]memoryHead{}}
}

type memoryKey struct {
	dir string
	rev digest.Digest
}

type memoryHead struct {
	head []byte
	size int64
	mod  time.Time
}

// maxMemoryHeadBytes bounds a Memory; when full it starts over, for every
// directory at once.
const maxMemoryHeadBytes = 64 << 20

// remember mirrors head, which the file at its path holds now.
func (c *headCache) remember(rev digest.Digest, head []byte) {
	if c.mem == nil {
		return
	}
	info, err := os.Stat(c.path(rev))
	if err != nil || info.Size() != int64(len(head)) {
		return
	}
	m := c.mem
	m.mu.Lock()
	defer m.mu.Unlock()
	key := memoryKey{c.dir, rev}
	if old, ok := m.heads[key]; ok {
		m.bytes -= len(old.head)
	}
	if m.bytes+len(head) > maxMemoryHeadBytes {
		clear(m.heads)
		m.bytes = 0
	}
	m.heads[key] = memoryHead{head: slices.Clone(head), size: info.Size(), mod: info.ModTime()}
	m.bytes += len(head)
}

func (c *headCache) recall(rev digest.Digest) ([]byte, bool) {
	if c.mem == nil {
		return nil, false
	}
	c.mem.mu.Lock()
	m, ok := c.mem.heads[memoryKey{c.dir, rev}]
	c.mem.mu.Unlock()
	if !ok {
		return nil, false
	}
	info, err := os.Stat(c.path(rev))
	if err != nil || info.Size() != m.size || !info.ModTime().Equal(m.mod) {
		c.forget(rev)
		return nil, false
	}
	return slices.Clone(m.head), true
}

func (c *headCache) forget(rev digest.Digest) {
	if c.mem == nil {
		return
	}
	m := c.mem
	m.mu.Lock()
	defer m.mu.Unlock()
	key := memoryKey{c.dir, rev}
	if h, ok := m.heads[key]; ok {
		m.bytes -= len(h.head)
		delete(m.heads, key)
	}
}

// read returns a cached head that still matches its digest. Anything else is
// treated as absent and removed, so a damaged file costs one fetch.
func (c *headCache) read(rev digest.Digest) ([]byte, bool) {
	if head, ok := c.recall(rev); ok {
		return head, true
	}
	head, ok := c.readFile(rev)
	if ok {
		c.remember(rev, head)
	}
	return head, ok
}

func (c *headCache) readFile(rev digest.Digest) ([]byte, bool) {
	file, err := os.Open(c.path(rev))
	if err != nil {
		return nil, false
	}
	head, err := io.ReadAll(io.LimitReader(file, storage.MaxHeadBytes+1))
	_ = file.Close()
	if err != nil {
		return nil, false
	}
	if len(head) == 0 || len(head) > storage.MaxHeadBytes || storage.Sum(head) != rev {
		_ = os.Remove(c.path(rev))
		return nil, false
	}
	return head, true
}

// write stores a head. It is best effort: a cache that cannot be written only
// means the next run fetches the head again. A file already there is left to
// read, which checks it.
func (c *headCache) write(rev digest.Digest, head []byte) {
	if storage.Sum(head) != rev {
		return
	}
	if _, err := os.Stat(c.path(rev)); err == nil {
		return
	}
	if err := os.MkdirAll(c.dir, 0o700); err != nil {
		return
	}
	if err := fsutil.WriteFileAtomicWith(c.path(rev), head, 0o600, fsutil.AtomicOptions{NoSync: true}); err != nil {
		return
	}
	c.remember(rev, head)
}

// Publish keeps the head of what this device published, which it reads next.
func (c *headCache) Publish(ctx context.Context, o storage.Object) error {
	if err := c.Store.Publish(ctx, o); err != nil {
		return err
	}
	c.write(o.Rev, o.Head)
	return nil
}

func (c *headCache) Delete(ctx context.Context, kind storage.Kind, scope string, rev digest.Digest) error {
	err := c.Store.Delete(ctx, kind, scope, rev)
	if err == nil || errors.Is(err, storage.ErrNotFound) {
		_ = os.Remove(c.path(rev))
		c.forget(rev)
		c.mu.Lock()
		delete(c.listed[listing{kind, scope}], rev)
		c.mu.Unlock()
	}
	return err
}
