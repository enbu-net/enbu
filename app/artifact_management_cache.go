package app

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"sync"

	"github.com/enbu-net/enbu/pkg/fsutil"
	"github.com/enbu-net/enbu/pkg/storage"
	"github.com/enbu-net/enbu/pkg/storage/local"
	"github.com/opencontainers/go-digest"
)

// managementCache keeps signed Control and Keys frames (and their pages)
// on the device, by address, for every operation. Without it each command
// downloaded and re-verified every Control since genesis, several times,
// so its requests grew with history. A cached frame is the exact bytes of
// its name: the digest is checked on every read and the signatures are
// verified again, so it is only as trusted as a fresh download. Discovery,
// presence and deletion still go to the backend, and so does every other
// kind, baselines included.
//
// An OCI registry finds dependencies through the root manifest that
// published them. A Control answered here never had its manifest read, so
// a dependency the backend cannot locate makes the cache read, newest
// first, the roots it answered, until the dependency is found.
type managementCache struct {
	storage.Store
	cache    storage.Store
	dir      string
	graph    bool
	mu       sync.Mutex
	locateMu sync.Mutex
	served   []digest.Digest        // Control roots answered here and not read remotely
	read     map[digest.Digest]bool // Control roots this operation read remotely
	staged   []string               // dependency names published since the last root
}

// prefetchWidth is how many Controls a listing downloads at once. A device
// that was away reads the Controls it missed in a few round trips instead
// of one after another; the loader then verifies them from the cache.
const prefetchWidth = 8

// prefetchLimit bounds the Controls one listing downloads ahead of the
// loader, so a padded listing cannot fill the cache; the loader itself stops
// at its own record budget.
const prefetchLimit = 1024

// locatorDir holds, per dependency name, the root that located it on a
// registry, so the next miss reads that root instead of walking history.
const locatorDir = "locators"

// managementKind reports the immutable signed frames that no retention deletes
// while a Control references them.
func managementKind(k storage.Kind) bool {
	return k == storage.ArtifactControl || k == storage.ArtifactKeys || k == storage.ArtifactPage
}

func withManagementCache(remote storage.Store, dir string) storage.Store {
	if m, ok := remote.(*managementCache); ok {
		remote = m.Store
	}
	return &managementCache{Store: remote, cache: local.New(filepath.Join(dir, "metadata")), dir: dir, graph: storage.ArtifactGraph(remote), read: map[digest.Digest]bool{}}
}

func (s *managementCache) FetchHead(ctx context.Context, kind storage.Kind, ref digest.Digest) ([]byte, error) {
	if !managementKind(kind) {
		return s.fetchRemote(ctx, kind, ref)
	}
	// The local store reads a frame only if it matches its address.
	if raw, err := s.cache.FetchHead(ctx, kind, ref); err == nil {
		if kind == storage.ArtifactControl {
			s.mu.Lock()
			if !s.read[ref] && !slices.Contains(s.served, ref) {
				s.served = append(s.served, ref)
			}
			s.mu.Unlock()
		}
		return raw, nil
	}
	raw, err := s.fetchRemote(ctx, kind, ref)
	if err != nil {
		return nil, err
	}
	// Cache writes are optional. A full or damaged cache can be rebuilt.
	_ = s.cache.Publish(ctx, storage.Object{Kind: kind, Rev: ref, Head: raw})
	return raw, nil
}

func (s *managementCache) fetchRemote(ctx context.Context, kind storage.Kind, ref digest.Digest) ([]byte, error) {
	// Remember the indexed-root count before the first dependency lookup.
	// If a sibling indexes a root while this lookup misses, retry against
	// that newer index before walking the remaining roots.
	known := 0
	if s.graph && !kind.ArtifactRoot() {
		s.mu.Lock()
		known = len(s.read)
		s.mu.Unlock()
	}
	raw, err := s.Store.FetchHead(ctx, kind, ref)
	if err == nil && storage.Sum(raw) != ref {
		return nil, storage.ErrCorrupt
	}
	if err == nil && kind == storage.ArtifactControl {
		s.readRemotely(ref)
	}
	if err == nil || !s.graph || kind.ArtifactRoot() || !errors.Is(err, storage.ErrNotFound) {
		return raw, err
	}
	return s.locate(ctx, kind, ref, err, known)
}

// locate reads the roots that may have published a dependency: first the
// one that located it last time, then those answered here in the order the
// loader asked for them (each head before its ancestors).
// Each read root indexes its layers, so the dependency is then tried again.
// The remembered root is only a hint: a wrong one costs one read.
func (s *managementCache) locate(ctx context.Context, kind storage.Kind, ref digest.Digest, missing error, known int) ([]byte, error) {
	name, err := storage.Name(kind, ref)
	if err != nil {
		return nil, err
	}
	hint := filepath.Join(s.dir, locatorDir, name)
	hinted, _ := os.ReadFile(hint) // a missing or damaged hint is optional
	hintedRoot := digest.Digest(hinted)
	s.mu.Lock()
	roots := slices.Clone(s.served)
	if storage.IsDigest(hintedRoot) && !s.read[hintedRoot] {
		roots = slices.DeleteFunc(roots, func(root digest.Digest) bool { return root == hintedRoot })
		roots = slices.Insert(roots, 0, hintedRoot)
	}
	changed := len(s.read) != known
	s.mu.Unlock()
	if changed {
		// A root that was indexed after our original lookup may no longer
		// appear in served. The dependency read itself never holds locateMu.
		if raw, err := s.Store.FetchHead(ctx, kind, ref); !errors.Is(err, storage.ErrNotFound) {
			return checkedDependency(raw, err, ref)
		}
	}
	for _, root := range roots {
		if err := s.indexRoot(ctx, root); errors.Is(err, storage.ErrNotFound) {
			continue
		} else if err != nil {
			return nil, err
		}
		raw, err := s.Store.FetchHead(ctx, kind, ref)
		if errors.Is(err, storage.ErrNotFound) {
			continue
		}
		raw, err = checkedDependency(raw, err, ref)
		if err == nil {
			// The hint is optional, like the cache.
			_ = s.writeHint(name, root)
		}
		return raw, err
	}
	return nil, missing
}

// indexRoot serializes only manifest indexing. The layer fetch must stay
// outside this lock, so multiple missing pages really can travel together.
func (s *managementCache) indexRoot(ctx context.Context, root digest.Digest) error {
	s.locateMu.Lock()
	defer s.locateMu.Unlock()
	s.mu.Lock()
	done := s.read[root]
	s.mu.Unlock()
	if done {
		return nil
	}
	if err := storage.IndexArtifactRoot(ctx, s.Store, storage.ArtifactControl, root); err != nil {
		return err
	}
	s.readRemotely(root)
	return nil
}

func checkedDependency(raw []byte, err error, ref digest.Digest) ([]byte, error) {
	if err == nil && storage.Sum(raw) != ref {
		return nil, storage.ErrCorrupt
	}
	return raw, err
}

// NoteArtifactRoot adds a Control this operation uses without fetching it
// (verified earlier in the process) to the roots a dependency search walks.
func (s *managementCache) NoteArtifactRoot(kind storage.Kind, rev digest.Digest) {
	if kind != storage.ArtifactControl {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.read[rev] && !slices.Contains(s.served, rev) {
		s.served = append(s.served, rev)
	}
}

// writeHint records that root's manifest locates the dependency name.
func (s *managementCache) writeHint(name string, root digest.Digest) error {
	hint := filepath.Join(s.dir, locatorDir, name)
	if err := os.MkdirAll(filepath.Dir(hint), 0o700); err != nil {
		return err
	}
	return fsutil.WriteFileAtomic(hint, []byte(root), 0o600)
}

// readRemotely notes a root whose layers this operation's store indexed.
func (s *managementCache) readRemotely(root digest.Digest) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.read[root] = true
	s.served = slices.DeleteFunc(s.served, func(d digest.Digest) bool { return d == root })
}

// Discover lists from the backend, and for Controls also downloads the
// listed ones this device does not have yet, several at a time.
func (s *managementCache) Discover(ctx context.Context, kind storage.Kind) ([]digest.Digest, error) {
	ids, err := s.Store.Discover(ctx, kind)
	if err != nil || kind != storage.ArtifactControl {
		return ids, err
	}
	// Listing the cache reads names only; a damaged frame is fetched again
	// when the loader reads it.
	cached, _ := s.cache.Discover(ctx, kind)
	have := make(map[digest.Digest]bool, len(cached))
	for _, id := range cached {
		have[id] = true
	}
	var wg sync.WaitGroup
	defer wg.Wait()
	slots := make(chan struct{}, prefetchWidth)
	budget := prefetchLimit
	for _, id := range ids {
		if have[id] {
			continue
		}
		// Beyond the budget, the loader fetches what it needs one by one.
		if budget == 0 {
			break
		}
		budget--
		select {
		case slots <- struct{}{}:
		case <-ctx.Done():
			return ids, nil
		}
		wg.Go(func() {
			defer func() { <-slots }()
			// A failure here is the loader's to report when it reads id.
			if raw, err := s.Store.FetchHead(ctx, kind, id); err == nil && storage.Sum(raw) == id {
				s.readRemotely(id)
				_ = s.cache.Publish(ctx, storage.Object{Kind: kind, Rev: id, Head: raw})
			}
		})
	}
	return ids, nil
}

// Publish also keeps what this device signs, so its next command need not
// download it back.
func (s *managementCache) Publish(ctx context.Context, o storage.Object) error {
	if err := s.Store.Publish(ctx, o); err != nil {
		return err
	}
	if managementKind(o.Kind) && storage.Sum(o.Head) == o.Rev {
		_ = s.cache.Publish(ctx, o)
	}
	if s.graph {
		s.stage(o)
	}
	return nil
}

// stage remembers, on a graph store, which root carries the dependencies
// published before it: a Control's dependencies get a locator hint, so the
// next operation (accepting the Control it just published, for one) finds
// them through that root's manifest before any older one.
func (s *managementCache) stage(o storage.Object) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !o.Kind.ArtifactRoot() {
		if name, err := storage.Name(o.Kind, o.Rev); err == nil {
			s.staged = append(s.staged, name)
		}
		return
	}
	staged := s.staged
	s.staged = nil
	if o.Kind != storage.ArtifactControl {
		return
	}
	for _, name := range staged {
		// The hint is optional, like the cache.
		_ = s.writeHint(name, o.Rev)
	}
}

func (s *managementCache) ForOperation() storage.Store {
	return &managementCache{Store: storage.Operation(s.Store), cache: s.cache, dir: s.dir, graph: s.graph, read: map[digest.Digest]bool{}}
}

func (s *managementCache) PrefersParallelReads() bool { return storage.PrefersParallelReads(s.Store) }

func (s *managementCache) UsesArtifactGraph() bool { return s.graph }

func (s *managementCache) CanDelete() bool { return storage.CanDelete(s.Store) }

func (s *managementCache) IndexArtifactRoot(ctx context.Context, kind storage.Kind, rev digest.Digest) error {
	return storage.IndexArtifactRoot(ctx, s.Store, kind, rev)
}

func (s *managementCache) Present(ctx context.Context, kind storage.Kind, rev digest.Digest) (bool, error) {
	return storage.Present(ctx, s.Store, kind, rev)
}

func (s *managementCache) IndexArtifactManifest(manifest, commit digest.Digest) {
	if index, ok := s.Store.(interface {
		IndexArtifactManifest(manifest, commit digest.Digest)
	}); ok {
		index.IndexArtifactManifest(manifest, commit)
	}
}
