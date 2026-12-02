package storage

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
	"github.com/opencontainers/go-digest"
)

// headCache keeps the heads it fetched in a local directory. A head is named by
// its digest and never changes, so a cached copy that still matches its digest
// is the same object storage holds; the cache needs no trust and no expiry.
//
// It only answers for revisions that the latest listing of their scope showed.
// What storage shows is still decided by storage: a revision that was deleted,
// or never listed, is fetched from the backend like before, so a cache entry
// never brings back a revision storage no longer has.
type headCache struct {
	Store
	dir string

	mu     sync.Mutex
	listed map[listing]map[digest.Digest]bool
	// packs holds, per pack scope, the pack chain this cache loaded, or nil
	// once it looked and found none that loads.
	packs map[string]*loadedPack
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
	kind  Kind
	scope string
}

// WithHeadCache returns s with its heads cached under dir. Payloads are not
// cached: they are read only for the few revisions whose content is used.
func WithHeadCache(s Store, dir string) Store {
	return &headCache{Store: s, dir: dir, listed: map[listing]map[digest.Digest]bool{}, packs: map[string]*loadedPack{}, misses: map[string]int{}, skipped: map[string]int{}}
}

// CanDelete passes on whether the wrapped store can delete.
func (c *headCache) CanDelete() bool { return CanDelete(c.Store) }

func (c *headCache) path(rev digest.Digest) string {
	// The digest was validated, so its hex form is a safe file name.
	return filepath.Join(c.dir, rev.Encoded())
}

func (c *headCache) Discover(ctx context.Context, kind Kind, scope string) ([]digest.Digest, error) {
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

func (c *headCache) wasListed(kind Kind, scope string, rev digest.Digest) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.listed[listing{kind, scope}][rev]
}

func (c *headCache) FetchHead(ctx context.Context, kind Kind, scope string, rev digest.Digest) ([]byte, error) {
	if err := validateRef(kind, scope, rev); err != nil {
		return nil, err
	}
	if c.wasListed(kind, scope, rev) {
		if head, ok := c.read(rev); ok {
			return head, nil
		}
		if p := c.packFor(ctx, kind, scope); p != nil {
			if e, ok := p.heads[rev]; ok {
				c.write(rev, e.head)
				return slices.Clone(e.head), nil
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

// memoryHeads mirrors in memory the heads this process read from or wrote to
// each cache directory, so an operation that walks every Control and key
// bundle does not read a file for each one again. It is keyed by directory
// and answers only while the file it mirrors is still there unchanged (same
// size and modification time), so it answers exactly what that directory
// would: a removed or damaged file is never answered from memory, and whether
// an entry was evicted never changes what a read returns or fetches.
var memoryHeads = struct {
	sync.Mutex
	heads map[memoryKey]memoryHead
	bytes int
}{heads: map[memoryKey]memoryHead{}}

type memoryKey struct {
	dir string
	rev digest.Digest
}

type memoryHead struct {
	head []byte
	size int64
	mod  time.Time
}

// maxMemoryHeadBytes bounds memoryHeads; when full it starts over, for every
// directory at once.
const maxMemoryHeadBytes = 64 << 20

// remember mirrors head, which the file at its path holds now.
func (c *headCache) remember(rev digest.Digest, head []byte) {
	info, err := os.Stat(c.path(rev))
	if err != nil || info.Size() != int64(len(head)) {
		return
	}
	memoryHeads.Lock()
	defer memoryHeads.Unlock()
	key := memoryKey{c.dir, rev}
	if old, ok := memoryHeads.heads[key]; ok {
		memoryHeads.bytes -= len(old.head)
	}
	if memoryHeads.bytes+len(head) > maxMemoryHeadBytes {
		clear(memoryHeads.heads)
		memoryHeads.bytes = 0
	}
	memoryHeads.heads[key] = memoryHead{head: slices.Clone(head), size: info.Size(), mod: info.ModTime()}
	memoryHeads.bytes += len(head)
}

func (c *headCache) recall(rev digest.Digest) ([]byte, bool) {
	memoryHeads.Lock()
	m, ok := memoryHeads.heads[memoryKey{c.dir, rev}]
	memoryHeads.Unlock()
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
	memoryHeads.Lock()
	defer memoryHeads.Unlock()
	key := memoryKey{c.dir, rev}
	if m, ok := memoryHeads.heads[key]; ok {
		memoryHeads.bytes -= len(m.head)
		delete(memoryHeads.heads, key)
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
	head, err := io.ReadAll(io.LimitReader(file, MaxHeadBytes+1))
	_ = file.Close()
	if err != nil {
		return nil, false
	}
	if len(head) == 0 || len(head) > MaxHeadBytes || digest.FromBytes(head) != rev {
		_ = os.Remove(c.path(rev))
		return nil, false
	}
	return head, true
}

// write stores a head. It is best effort: a cache that cannot be written only
// means the next run fetches the head again. A file already there is left to
// read, which checks it.
func (c *headCache) write(rev digest.Digest, head []byte) {
	if digest.FromBytes(head) != rev {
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
func (c *headCache) Publish(ctx context.Context, o Object) error {
	if err := c.Store.Publish(ctx, o); err != nil {
		return err
	}
	c.write(o.Rev, o.Head)
	return nil
}

func (c *headCache) Delete(ctx context.Context, kind Kind, scope string, rev digest.Digest) error {
	err := c.Store.Delete(ctx, kind, scope, rev)
	if err == nil || errors.Is(err, ErrNotFound) {
		_ = os.Remove(c.path(rev))
		c.forget(rev)
		c.mu.Lock()
		delete(c.listed[listing{kind, scope}], rev)
		c.mu.Unlock()
	}
	return err
}
