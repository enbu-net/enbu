package storage

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"sync"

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
	// generation names what the directory holds for memoryHeads; empty until
	// read from, or written to, the directory's generationFile.
	generation string
}

// generationFile holds a random name the directory is given when it is made,
// so a directory removed and made again starts with an empty memory mirror,
// as it starts with no files. It is not a digest's hex form, so no head
// overwrites it.
const generationFile = ".generation"

type listing struct {
	kind  Kind
	scope string
}

// WithHeadCache returns s with its heads cached under dir. Payloads are not
// cached: they are read only for the few revisions whose content is used.
func WithHeadCache(s Store, dir string) Store {
	return &headCache{Store: s, dir: dir, listed: map[listing]map[digest.Digest]bool{}}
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
	}
	head, err := c.Store.FetchHead(ctx, kind, scope, rev)
	if err != nil {
		return nil, err
	}
	c.write(rev, head)
	return head, nil
}

// memoryHeads mirrors in memory the heads this process read from or wrote to
// each cache directory, so an operation that walks every Control and key
// bundle does not read a file for each one again. It is keyed by the
// directory's generation, so it answers what that directory would: never a
// head of a directory that was removed since.
var memoryHeads = struct {
	sync.Mutex
	heads map[memoryKey][]byte
	bytes int
}{heads: map[memoryKey][]byte{}}

type memoryKey struct {
	generation string
	rev        digest.Digest
}

// memoryGeneration returns the directory's generation, reading it once; empty
// means the directory has none yet, and memory is not used.
func (c *headCache) memoryGeneration() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.generation == "" {
		if b, err := os.ReadFile(filepath.Join(c.dir, generationFile)); err == nil && len(b) == 2*generationBytes {
			c.generation = string(b)
		}
	}
	return c.generation
}

const generationBytes = 16

// ensureGeneration gives the existing directory a generation if it has none.
// It is best effort, like every write of the cache.
func (c *headCache) ensureGeneration() {
	if c.memoryGeneration() != "" {
		return
	}
	var b [generationBytes]byte
	if _, err := rand.Read(b[:]); err != nil {
		return
	}
	generation := hex.EncodeToString(b[:])
	if fsutil.WriteFileAtomicWith(filepath.Join(c.dir, generationFile), []byte(generation), 0o600, fsutil.AtomicOptions{NoSync: true}) != nil {
		return
	}
	c.mu.Lock()
	c.generation = generation
	c.mu.Unlock()
}

// maxMemoryHeadBytes bounds memoryHeads; when full it starts over, for every
// directory at once. The mirror outlives the files: a long-lived process (the
// desktop app, enbu rpc) keeps answering from memory after its cache
// directory loses a file. That is harmless, since heads are named by their
// digest and verified by their readers, and the listing still decides what
// may be answered. A removed directory takes its generation with it.
const maxMemoryHeadBytes = 64 << 20

func (c *headCache) remember(rev digest.Digest, head []byte) {
	generation := c.memoryGeneration()
	if generation == "" {
		return
	}
	memoryHeads.Lock()
	defer memoryHeads.Unlock()
	key := memoryKey{generation, rev}
	if _, ok := memoryHeads.heads[key]; ok {
		return
	}
	if memoryHeads.bytes+len(head) > maxMemoryHeadBytes {
		clear(memoryHeads.heads)
		memoryHeads.bytes = 0
	}
	memoryHeads.heads[key] = slices.Clone(head)
	memoryHeads.bytes += len(head)
}

func (c *headCache) recall(rev digest.Digest) ([]byte, bool) {
	generation := c.memoryGeneration()
	if generation == "" {
		return nil, false
	}
	memoryHeads.Lock()
	defer memoryHeads.Unlock()
	head, ok := memoryHeads.heads[memoryKey{generation, rev}]
	return slices.Clone(head), ok
}

func (c *headCache) forget(rev digest.Digest) {
	generation := c.memoryGeneration()
	if generation == "" {
		return
	}
	memoryHeads.Lock()
	defer memoryHeads.Unlock()
	key := memoryKey{generation, rev}
	if head, ok := memoryHeads.heads[key]; ok {
		memoryHeads.bytes -= len(head)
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
// means the next run fetches the head again.
func (c *headCache) write(rev digest.Digest, head []byte) {
	if digest.FromBytes(head) != rev {
		return
	}
	if c.memoryGeneration() == "" {
		if err := os.MkdirAll(c.dir, 0o700); err != nil {
			return
		}
		c.ensureGeneration()
	}
	c.remember(rev, head)
	if _, err := os.Stat(c.path(rev)); err == nil {
		return
	}
	if err := os.MkdirAll(c.dir, 0o700); err != nil {
		return
	}
	_ = fsutil.WriteFileAtomicWith(c.path(rev), head, 0o600, fsutil.AtomicOptions{NoSync: true})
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
