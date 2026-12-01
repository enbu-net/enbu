package storage

import (
	"context"
	"crypto/rand"
	"encoding/binary"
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
	c.writeFile(rev, head)
}

// writeFile stores a head the caller verified on disk only.
func (c *headCache) writeFile(rev digest.Digest, head []byte) {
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

// packScope is the scope of the packs that hold objects of kind in scope, and
// whether packs hold that kind at all.
func packScope(kind Kind, scope string) (string, bool) {
	switch kind {
	case KindControl, KindRequest:
		return "", true
	case KindState, KindCompaction, KindKeys:
		return scope, true
	}
	return "", false
}

// listedIn returns the revisions the latest listings of the pack scope's
// kinds showed, by kind, sorted.
func (c *headCache) listedIn(packScope string) map[Kind][]digest.Digest {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := map[Kind][]digest.Digest{}
	for _, kind := range packKinds(packScope) {
		for rev := range c.listed[listing{kind, packScope}] {
			out[kind] = append(out[kind], rev)
		}
		slices.Sort(out[kind])
	}
	return out
}

// cached reports whether the head of rev is in memory or on disk.
func (c *headCache) cached(rev digest.Digest) bool {
	if _, ok := c.recall(rev); ok {
		return true
	}
	_, err := os.Stat(c.path(rev))
	return err == nil
}

// packFor returns the pack chain of the scope that holds kind, or nil. It
// loads it once, after this cache fetched packAfterMisses heads of the scope
// one by one, when the listings it saw still lack at least minPackHeads.
func (c *headCache) packFor(ctx context.Context, kind Kind, scope string) *loadedPack {
	ps, ok := packScope(kind, scope)
	if !ok {
		return nil
	}
	if p, done := c.lookedFor(ps); done {
		return p
	}
	// Heads are fetched concurrently: one of them looks for the pack while
	// the others wait for it.
	c.packMu.Lock()
	defer c.packMu.Unlock()
	p, done := c.lookedFor(ps)
	if done {
		return p
	}
	c.mu.Lock()
	gen, fetched := c.gen, c.misses[ps]
	c.mu.Unlock()
	if fetched < packAfterMisses {
		// A few heads come one by one: a device that is nearly up to date,
		// or one that only lacks heads it never reads, loads no pack.
		return nil
	}
	missing := 0
	for _, revs := range c.listedIn(ps) {
		for _, rev := range revs {
			if !c.cached(rev) {
				missing++
			}
		}
	}
	if missing < minPackHeads {
		// Few enough to fetch one by one; count again after a new listing.
		c.mu.Lock()
		c.skipped[ps] = gen
		c.mu.Unlock()
		return nil
	}
	p, err := c.loadPacks(ctx, ps)
	if err != nil {
		p = nil // fetched one by one, as without packs
	}
	c.mu.Lock()
	c.packs[ps] = p
	c.mu.Unlock()
	return p
}

// loadPacks loads the newest pack chain of the pack scope and keeps its heads
// on disk, so the next store over the directory (one operation opens several,
// and so does the next process) reads them there instead of loading the chain
// again. A pack carries no authority: the heads are named by their digest,
// and the cache still answers only for listed ones.
func (c *headCache) loadPacks(ctx context.Context, ps string) (*loadedPack, error) {
	p, err := loadPacks(ctx, c, ps)
	if err != nil || p == nil {
		return p, err
	}
	for rev, e := range p.heads {
		if digest.FromBytes(e.head) == rev {
			c.writeFile(rev, e.head)
		}
	}
	return p, nil
}

// lookedFor returns the pack chain of the pack scope and true once this cache
// loaded it or found none, or decided its listings lack too few heads.
func (c *headCache) lookedFor(ps string) (*loadedPack, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if p, ok := c.packs[ps]; ok {
		return p, true
	}
	gen, ok := c.skipped[ps]
	return nil, ok && gen == c.gen
}

// MaintainPacks adds a pack for each scope in which this cache fetched at
// least minPackHeads heads one by one, holding the listed heads the newest
// pack chain lacks, so the next device that has not seen them reads them in a
// few requests. Only a store that caches heads packs; any other does nothing.
// It is best effort: a store that may not publish, or a pack that fails,
// changes nothing but the number of requests later reads take.
func MaintainPacks(ctx context.Context, s Store) error {
	c, ok := s.(*headCache)
	if !ok {
		return nil
	}
	var errs []error
	for _, ps := range c.packScopes() {
		if err := c.maintainPack(ctx, ps); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

// packScopes lists, sorted, the pack scopes in which this cache fetched at
// least minPackHeads heads one by one.
func (c *headCache) packScopes() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	seen := map[string]bool{}
	var out []string
	for ps, n := range c.misses {
		if n >= minPackHeads && !seen[ps] {
			seen[ps] = true
			out = append(out, ps)
		}
	}
	slices.Sort(out)
	return out
}

func (c *headCache) maintainPack(ctx context.Context, ps string) error {
	c.mu.Lock()
	c.misses[ps] = 0
	c.mu.Unlock()
	listed := c.listedIn(ps)
	n := 0
	for _, revs := range listed {
		n += len(revs)
	}
	if n < minPackHeads {
		return nil
	}
	// Extend the newest chain, not one this process loaded earlier.
	p, err := c.loadPacks(ctx, ps)
	if err != nil {
		return err
	}
	var missing []packEntry
	var all []packEntry
	for _, kind := range packKinds(ps) {
		for _, rev := range listed[kind] {
			if e, ok := p.entry(rev); ok {
				all = append(all, e)
				continue
			}
			head, ok := c.read(rev)
			if !ok {
				continue // packed by a device that holds it
			}
			e := packEntry{kind: kind, rev: rev, head: head}
			all, missing = append(all, e), append(missing, e)
		}
	}
	if len(missing) < minPackHeads {
		return nil
	}
	base, entries := p, missing
	if p == nil || p.depth >= maxPackDepth {
		base, entries = nil, all
	}
	entries = withinPayload(entries)
	next, err := publishPack(ctx, c.Store, ps, base, entries)
	if err != nil {
		return err
	}
	c.mu.Lock()
	c.packs[ps] = next
	c.mu.Unlock()
	return nil
}

// withinPayload keeps the entries that fit in one pack, in order.
func withinPayload(entries []packEntry) []packEntry {
	size := 0
	for i, e := range entries {
		size += 1 + binary.MaxVarintLen64 + len(e.head)
		if size > maxPackPayload {
			return entries[:i]
		}
	}
	return entries
}
