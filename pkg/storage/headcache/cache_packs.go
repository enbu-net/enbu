package headcache

import (
	"context"
	"errors"
	"os"
	"slices"

	"github.com/enbu-net/enbu/pkg/storage"
	"github.com/opencontainers/go-digest"
)

const (
	// minPackHeads is how many listed heads a pack chain must lack before a
	// writer adds a pack, and how many a reader must lack before it loads one.
	minPackHeads = 64
	// packAfterMisses is how many heads of a scope a reader fetches one by
	// one before it looks for a pack.
	packAfterMisses = 8
)

// The head cache's use of packs: loading a chain when many heads are missing,
// and adding a pack as a session closes (pack.go holds the format).

// packScope is the scope of the packs that hold objects of kind in scope, and
// whether packs hold that kind at all.
func packScope(kind storage.Kind, scope string) (string, bool) {
	switch kind {
	case storage.KindControl:
		return "", true
	case storage.KindState, storage.KindCompaction, storage.KindKeys:
		return scope, true
	case storage.KindPack, storage.KindRequest:
		return "", false
	}
	return "", false
}

// listedIn returns the revisions the latest listings of the pack scope's
// kinds showed, by kind, sorted.
func (c *headCache) listedIn(packScope string) map[storage.Kind][]digest.Digest {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := map[storage.Kind][]digest.Digest{}
	for _, kind := range storage.PackKinds(packScope) {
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
func (c *headCache) packFor(ctx context.Context, kind storage.Kind, scope string) *storage.Packs {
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
func (c *headCache) loadPacks(ctx context.Context, ps string) (*storage.Packs, error) {
	p, err := storage.LoadPacks(ctx, c, ps)
	if err != nil {
		return nil, err
	}
	// Only heads a listing showed: a pack that names unlisted ones would
	// otherwise make the cache write a file for each.
	for rev, e := range p.All() {
		if c.wasListed(e.Kind, ps, rev) {
			c.write(rev, e.Head)
		}
	}
	return p, nil
}

// lookedFor returns the pack chain of the pack scope and true once this cache
// loaded it or found none, or decided its listings lack too few heads.
func (c *headCache) lookedFor(ps string) (*storage.Packs, bool) {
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
func MaintainPacks(ctx context.Context, s storage.Store) error {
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
	// Extend the newest chain, not one this process loaded earlier, or
	// start one.
	p, err := c.loadPacks(ctx, ps)
	if err != nil && !errors.Is(err, storage.ErrNoPack) {
		return err
	}
	var missing []storage.PackEntry
	var all []storage.PackEntry
	for _, kind := range storage.PackKinds(ps) {
		for _, rev := range listed[kind] {
			if e, ok := p.Entry(rev); ok {
				all = append(all, e)
				continue
			}
			head, ok := c.read(rev)
			if !ok {
				continue // packed by a device that holds it
			}
			e := storage.PackEntry{Kind: kind, Rev: rev, Head: head}
			all, missing = append(all, e), append(missing, e)
		}
	}
	if len(missing) < minPackHeads {
		return nil
	}
	base, entries := storage.PlanPack(p, missing, all)
	next, err := storage.PublishPack(ctx, c.Store, ps, base, entries)
	if err != nil {
		return err
	}
	c.mu.Lock()
	c.packs[ps] = next
	c.mu.Unlock()
	return nil
}
