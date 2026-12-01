package app

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	agecrypto "filippo.io/age"
	"github.com/enbu-net/enbu/pkg/apperr"
	"github.com/enbu-net/enbu/pkg/config"
	"github.com/enbu-net/enbu/pkg/fsutil"
	"github.com/enbu-net/enbu/pkg/storage"
	"github.com/opencontainers/go-digest"
)

// An environment names itself inside its own encrypted revisions, under keys
// no dotenv variable can have (a variable name has no ':'). So only members
// can read the list of environments, any member can create or rename one, and
// a rename made at the same time as an edit merges like any other change.
const (
	metaPrefix = "enbu:"
	// metaName is the environment's name.
	metaName = metaPrefix + "name"
	// metaDeleted marks an environment deleted without purging its revisions.
	metaDeleted = metaPrefix + "deleted"
)

func isMetaKey(key string) bool { return strings.HasPrefix(key, metaPrefix) }

// withoutMeta is what a person sees of a revision: its variables.
func withoutMeta(m map[string]string) map[string]string {
	if m == nil {
		return nil
	}
	out := make(map[string]string, len(m))
	for k, v := range m {
		if !isMetaKey(k) {
			out[k] = v
		}
	}
	return out
}

// settleMetaConflicts decides conflicts on the environment's own keys (not its
// files, which a person chooses like variables) the same way on
// every device, so two people renaming an environment at once never stop its
// secrets from being read: the smaller name wins, and a deletion only when
// every side deleted.
func settleMetaConflicts(r *resourceRead) {
	kept := r.conflicts[:0]
	for _, c := range r.conflicts {
		if !isEnvMetaKey(c.Key) {
			kept = append(kept, c)
			continue
		}
		var texts []string
		for _, v := range c.Candidates {
			if !v.Deleted {
				texts = append(texts, v.Text)
			}
		}
		if len(texts) == 0 {
			delete(r.secrets, c.Key)
			continue
		}
		if r.secrets == nil {
			r.secrets = map[string]string{}
		}
		r.secrets[c.Key] = slices.Min(texts)
	}
	r.conflicts = kept
}

// catalogEntry is one environment resource storage holds.
type catalogEntry struct {
	name     string // what commands call it; unique in any letter case
	resource string
	deleted  bool
	hidden   bool // the policy does not let this device read it, so its name stays unknown
}

// loadEnvironments fills the session's Environments from storage: every
// secrets resource with a revision a current member wrote, named by its own
// metadata. Until secrets/default has a revision, the implicit "default"
// stands for it.
func (s *session) loadEnvironments(ctx context.Context) error {
	if s.catalog != nil {
		return nil
	}
	entries, err := s.environmentCatalog(ctx)
	if err != nil {
		return err
	}
	envs := map[string]config.EnvironmentConfig{}
	implicit := true
	s.hiddenEnvironments = 0
	for _, e := range entries {
		if e.resource == config.ResourcePrefix+config.DefaultEnvironment {
			implicit = false
		}
		if e.hidden {
			// Not even its name: only that there is one.
			s.hiddenEnvironments++
			continue
		}
		if !e.deleted {
			envs[e.name] = config.EnvironmentConfig{Output: config.DefaultOutput(e.name), Incarnation: strings.TrimPrefix(e.resource, config.ResourcePrefix)}
		}
	}
	// A workspace starts with "default", stored in secrets/default without a
	// revision until someone writes to it, so creating another environment
	// does not make it vanish.
	if _, taken := envs[config.DefaultEnvironment]; implicit && !taken {
		envs[config.DefaultEnvironment] = config.EnvironmentConfig{Output: config.DefaultOutput(config.DefaultEnvironment), Incarnation: config.DefaultEnvironment}
	}
	// Another session may share the config this one was opened with.
	cfg := *s.cfg
	cfg.Environments = envs
	s.cfg = &cfg
	s.catalog = entries
	return nil
}

// environmentCatalog lists every secrets resource of the workspace that holds a
// revision by a current member, deleted ones included, named uniquely. A
// resource this device read before must still be readable: storage that stops
// listing it is a rollback, not an environment nobody needs.
func (s *session) environmentCatalog(ctx context.Context) ([]catalogEntry, error) {
	accepted, err := s.cps.Resources()
	if err != nil {
		return nil, err
	}
	known := map[string]bool{}
	resources := []string{}
	for _, r := range accepted {
		if strings.HasPrefix(r, config.ResourcePrefix) {
			known[storage.StateScope(s.workspace, r)] = true
			resources = append(resources, r)
		}
	}
	scopes, err := s.store.Scopes(ctx)
	if err != nil {
		return nil, storageError(err)
	}
	examined := 0
	for _, scope := range scopes {
		if known[scope] {
			continue
		}
		if examined >= s.app.Limits.examinedScopes() {
			break
		}
		examined++
		resource, err := s.scopeResource(ctx, scope)
		if apperr.Is(err, apperr.CodeInvalidArgument) {
			// Anyone able to write to storage can fill a scope with junk; a
			// scope nobody can identify names no environment.
			continue
		}
		if err != nil {
			return nil, err
		}
		if resource != "" {
			known[scope] = true
			resources = append(resources, resource)
		}
	}
	slices.Sort(resources)
	resources = slices.Compact(resources)
	wasAccepted := map[string]bool{}
	for _, r := range accepted {
		wasAccepted[r] = true
	}
	var entries []catalogEntry
	for _, resource := range resources {
		e, ok, err := s.describeEnvironment(ctx, resource)
		if err != nil {
			switch {
			case s.diagnostic:
				// A diagnosis reports what is wrong with each environment.
				entries = append(entries, catalogEntry{resource: resource})
				continue
			case wasAccepted[resource]:
				// One this device may no longer read stays hidden, whatever
				// storage does to it.
				if ok, rerr := s.canRead(resource); rerr != nil {
					return nil, rerr
				} else if !ok {
					entries = append(entries, catalogEntry{resource: resource, hidden: true})
					continue
				}
				// Keep it listed under the name it had when this device
				// last read it, so reading it reports what is wrong while
				// the other environments stay usable. Without that name
				// nobody can tell which environment storage hides.
				s.loadNames()
				known, ok := s.names[resource]
				if !ok {
					return nil, unwrapTrusted(err)
				}
				entries = append(entries, catalogEntry{name: known.Name, resource: resource, deleted: known.Deleted})
				continue
			case errors.As(err, new(trustedUnreadable)):
				return nil, unwrapTrusted(err)
			}
			continue // anyone able to write to storage can leave junk there
		}
		if ok {
			entries = append(entries, e)
		}
	}
	nameEntries(entries)
	return entries, nil
}

// trustedUnreadable marks a resource a current member wrote that could not be
// read.
type trustedUnreadable struct{ err error }

func (e trustedUnreadable) Error() string { return e.err.Error() }
func (e trustedUnreadable) Unwrap() error { return e.err }

func unwrapTrusted(err error) error {
	var t trustedUnreadable
	if errors.As(err, &t) {
		return t.err
	}
	return err
}

// describeEnvironment reads what resource calls itself. ok is false when no
// current member wrote it.
func (s *session) describeEnvironment(ctx context.Context, resource string) (catalogEntry, bool, error) {
	e := catalogEntry{resource: resource}
	sv, err := s.loadResource(ctx, resource)
	if IsNotFoundError(err) {
		return e, false, nil
	}
	if err != nil {
		return e, false, err
	}
	accepted, err := s.cps.Accepted(resource)
	if err != nil {
		return e, false, err
	}
	heads := s.trustedHeads(sv, accepted)
	if len(heads) == 0 {
		return e, false, nil
	}
	if s.id == nil {
		return e, true, nil // doctor without keys: storage names only
	}
	if ok, err := s.canRead(resource); err != nil {
		return e, false, err
	} else if !ok {
		e.hidden = true
		return e, true, nil
	}
	refs := make([]digest.Digest, len(heads))
	for i, h := range heads {
		refs[i] = h.Digest
	}
	if cached, ok := s.cachedName(resource, refs); ok {
		e.name, e.deleted = cached.Name, cached.Deleted
		return e, true, nil
	}
	r, err := s.mergeResourceHeads(ctx, resource, sv, heads, nil)
	var noMatch *agecrypto.NoIdentityMatchError
	if errors.As(err, &noMatch) {
		// Not re-encrypted for this device yet: it still exists, by its
		// storage name until someone syncs it.
		return e, true, nil
	}
	if err != nil {
		// A current member wrote it, so this is no junk to skip: storage that
		// loses part of it is hiding an environment.
		return e, false, trustedUnreadable{err}
	}
	e.name = r.secrets[metaName]
	e.deleted = r.secrets[metaDeleted] != ""
	s.rememberName(resource, refs, e.name, e.deleted)
	return e, true, nil
}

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
	sum := sha256.Sum256([]byte(s.workspace + "\x00" + s.cfg.ControlGenesis))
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

// nameEntries gives every entry a name no other entry has in any letter case.
// When environments share a name (two people created or renamed one at the
// same time), every one of them gets its storage ID appended: none keeps the
// plain name, so a member cannot take over a name by making a second
// environment with it, and the people using it see they must rename one. A
// resource that does not say what it is called is named by its storage ID.
func nameEntries(entries []catalogEntry) {
	count := map[string]int{}
	for i := range entries {
		e := &entries[i]
		if e.hidden {
			continue
		}
		if !config.ValidEnvironmentName(e.name) {
			e.name = "env-" + shortID(strings.TrimPrefix(e.resource, config.ResourcePrefix))
			if e.resource == config.ResourcePrefix+config.DefaultEnvironment {
				e.name = config.DefaultEnvironment
			}
		}
		if !e.deleted {
			count[strings.ToLower(e.name)]++
		}
	}
	taken := map[string]bool{}
	for i := range entries {
		e := &entries[i]
		if e.deleted || e.hidden {
			continue
		}
		if count[strings.ToLower(e.name)] > 1 {
			e.name += "-" + shortID(strings.TrimPrefix(e.resource, config.ResourcePrefix))
		}
		// Resources differ, so a longer ID part soon tells them apart.
		base, n := e.name, 2
		for taken[strings.ToLower(e.name)] {
			e.name = fmt.Sprintf("%s-%d", base, n)
			n++
		}
		taken[strings.ToLower(e.name)] = true
	}
}

// shortID is the first 8 letters and digits of a storage ID.
func shortID(inc string) string {
	var b strings.Builder
	for _, r := range inc {
		if b.Len() >= 8 {
			break
		}
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
		}
	}
	return b.String()
}
