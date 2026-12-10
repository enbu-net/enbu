package app

import (
	"crypto/sha512"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"

	"github.com/enbu-net/enbu/pkg/fsutil"
	"github.com/opencontainers/go-digest"
)

// nameCacheEntry is what the heads of a resource call it. Revisions are
// immutable and named by their content, so the same heads always say the
// same; the cache only saves decrypting them again, which on a hardware key
// is slow.
type nameCacheEntry struct {
	Heads   []digest.Digest `json:"heads"`
	Name    string          `json:"name"`
	Deleted bool            `json:"deleted,omitempty"`
}

func (s *session) nameCachePath() string {
	sum := sha512.Sum384([]byte(s.workspace + "\x00" + s.cfg.ControlGenesis))
	return filepath.Join(s.app.CheckpointDir(), hex.EncodeToString(sum[:])+".names.json")
}

func (s *session) loadNames() {
	if s.names != nil {
		return
	}
	s.names = map[string]nameCacheEntry{}
	data, err := os.ReadFile(s.nameCachePath())
	if err != nil {
		return
	}
	// A damaged cache is only a slower read.
	_ = json.Unmarshal(data, &s.names)
}

func (s *session) cachedName(resource string, heads []digest.Digest) (nameCacheEntry, bool) {
	s.loadNames()
	e, ok := s.names[resource]
	return e, ok && sameDigests(e.Heads, heads)
}

// rememberName records what heads of resource call it. A diagnosis changes
// nothing on the device.
func (s *session) rememberName(resource string, heads []digest.Digest, name string, deleted bool) {
	if s.diagnostic {
		return
	}
	s.loadNames()
	sorted := slices.Clone(heads)
	slices.Sort(sorted)
	entry := nameCacheEntry{Heads: sorted, Name: name, Deleted: deleted}
	if prev, ok := s.names[resource]; ok && prev.Name == name && prev.Deleted == deleted && slices.Equal(prev.Heads, sorted) {
		return // already on disk: names are read from it for every session
	}
	s.names[resource] = entry
	if err := os.MkdirAll(s.app.CheckpointDir(), 0o700); err != nil {
		return
	}
	// Another enbu (the CLI beside the desktop app) may have written names
	// since this session read the file. A lost name makes a hidden environment
	// stop the whole list instead of reading as a rollback, so merge into what
	// is on disk now, under a lock.
	path := s.nameCachePath()
	lock, err := fsutil.LockFile(path+".lock", true)
	if err != nil {
		return
	}
	defer func() { _ = lock.Close() }()
	merged := map[string]nameCacheEntry{}
	if data, err := os.ReadFile(path); err == nil {
		_ = json.Unmarshal(data, &merged)
	}
	merged[resource] = entry
	s.names = merged
	data, err := json.Marshal(merged)
	if err != nil {
		return
	}
	_ = fsutil.WriteFileAtomic(path, data, 0o600)
}

func sameDigests(a, b []digest.Digest) bool {
	a, b = slices.Clone(a), slices.Clone(b)
	slices.Sort(a)
	slices.Sort(b)
	return slices.Equal(a, b)
}
