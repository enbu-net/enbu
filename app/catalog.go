package app

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	agecrypto "filippo.io/age"
	"github.com/enbu-net/enbu/pkg/apperr"
	"github.com/enbu-net/enbu/pkg/config"
	"github.com/enbu-net/enbu/pkg/environment"
	"github.com/enbu-net/enbu/pkg/storage"
	"github.com/enbu-net/enbu/pkg/wsp"
	"github.com/opencontainers/go-digest"
)

// settleMetaConflicts decides conflicts on the environment's own keys (not its
// files, which a person chooses like variables) the same way on
// every device, so two people renaming an environment at once never stop its
// content from being read: the smaller name wins, and a deletion only when
// every side deleted.
func settleMetaConflicts(r *resourceRead) {
	kept := r.conflicts[:0]
	for _, c := range r.conflicts {
		if !environment.IsEnvironmentKey(c.Key) {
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
			delete(r.content, c.Key)
			continue
		}
		if r.content == nil {
			r.content = map[string]string{}
		}
		r.content[c.Key] = slices.Min(texts)
	}
	r.conflicts = kept
}

// catalogEntry is one environment resource storage holds.
type catalogEntry struct {
	name     string // what commands call it; unique in any letter case
	own      string // the name its content gives, as read
	resource string
	deleted  bool
	hidden   bool // the policy does not let this device read it, so its name stays unknown
}

// loadEnvironments fills the session's Environments from storage: every
// environment resource with a revision a current member wrote, named by its own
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
		if e.resource == environment.ResourcePrefix+environment.DefaultName {
			implicit = false
		}
		if e.hidden {
			// Not even its name: only that there is one.
			s.hiddenEnvironments++
			continue
		}
		if !e.deleted {
			envs[e.name] = config.EnvironmentConfig{Output: environment.OutputFile(e.name), Incarnation: strings.TrimPrefix(e.resource, environment.ResourcePrefix)}
		}
	}
	// A workspace starts with "default", stored in secrets/default without a
	// revision until someone writes to it, so creating another environment
	// does not make it vanish.
	if _, taken := envs[environment.DefaultName]; implicit && !taken {
		envs[environment.DefaultName] = config.EnvironmentConfig{Output: environment.OutputFile(environment.DefaultName), Incarnation: environment.DefaultName}
	}
	// Another session may share the config this one was opened with.
	cfg := *s.cfg
	cfg.Environments = envs
	s.cfg = &cfg
	s.catalog = entries
	return nil
}

// environmentCatalog lists every environment resource of the workspace that holds a
// revision by a current member, deleted ones included, named uniquely. A
// resource this device read before must still be readable: storage that stops
// listing it is a rollback, not an environment nobody needs.
func (s *session) environmentCatalog(ctx context.Context) ([]catalogEntry, error) {
	accepted, err := s.cps.Resources()
	if err != nil {
		return nil, err
	}
	resources, err := s.catalogResources(ctx, accepted)
	if err != nil {
		return nil, err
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
			if e, ok, err = s.unreadableEntry(resource, wasAccepted[resource], err); err != nil {
				return nil, err
			}
		}
		if ok {
			entries = append(entries, e)
		}
	}
	nameEntries(entries)
	return entries, nil
}

// catalogResources are the environment resources this device accepted, plus
// those storage holds scopes of, up to the examined limit.
func (s *session) catalogResources(ctx context.Context, accepted []string) ([]string, error) {
	known := map[string]bool{}
	resources := []string{}
	for _, r := range accepted {
		if strings.HasPrefix(r, environment.ResourcePrefix) {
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
	return resources, nil
}

// unreadableEntry is the entry of resource, which describing failed with err,
// or false when the catalog leaves it out.
func (s *session) unreadableEntry(resource string, accepted bool, err error) (catalogEntry, bool, error) {
	switch {
	case s.diagnostic:
		// A diagnosis reports what is wrong with each environment.
		return catalogEntry{resource: resource}, true, nil
	case !junk(unwrapTrusted(err)):
		// Storage failed to answer: the environment may well be there,
		// under a name this device has not seen yet.
		return catalogEntry{}, false, unwrapTrusted(err)
	case accepted:
		// One this device may no longer read stays hidden, whatever
		// storage does to it.
		if ok, rerr := s.canRead(resource); rerr != nil {
			return catalogEntry{}, false, rerr
		} else if !ok {
			return catalogEntry{resource: resource, hidden: true}, true, nil
		}
		// Keep it listed under the name it had when this device last read
		// it, so reading it reports what is wrong while the other
		// environments stay usable. Without that name nobody can tell which
		// environment storage hides.
		s.loadNames()
		known, ok := s.names[resource]
		if !ok {
			return catalogEntry{}, false, unwrapTrusted(err)
		}
		return catalogEntry{name: known.Name, resource: resource, deleted: known.Deleted}, true, nil
	case errors.As(err, new(trustedUnreadableError)):
		return catalogEntry{}, false, unwrapTrusted(err)
	}
	return catalogEntry{}, false, nil // anyone able to write to storage can leave junk there
}

// junk reports whether err is about what storage holds (missing, damaged,
// oversized, unverifiable or older than this device accepted), rather than storage
// failing to answer.
func junk(err error) bool {
	return apperr.Is(err, apperr.CodeUntrusted) || apperr.Is(err, apperr.CodeArtifactNotFound) || apperr.Is(err, apperr.CodeRollback) ||
		errors.Is(err, wsp.ErrInvalid) || errors.Is(err, wsp.ErrUnknownStateControl) ||
		errors.Is(err, storage.ErrCorrupt) || errors.Is(err, storage.ErrNotFound) || errors.Is(err, storage.ErrTooLarge)
}

// trustedUnreadableError marks a resource a current member wrote that could not be
// read.
type trustedUnreadableError struct{ err error }

func (e trustedUnreadableError) Error() string { return e.err.Error() }
func (e trustedUnreadableError) Unwrap() error { return e.err }

func unwrapTrusted(err error) error {
	if t, ok := errors.AsType[trustedUnreadableError](err); ok {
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
	heads, err := s.trustedHeads(sv)
	if err != nil {
		return e, false, err
	}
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
		e.name, e.own, e.deleted = cached.Name, cached.Name, cached.Deleted
		return e, true, nil
	}
	r, err := s.mergeResourceHeads(ctx, resource, sv, heads, nil)
	if _, ok := errors.AsType[*agecrypto.NoIdentityMatchError](err); ok {
		// Not re-encrypted for this device yet: it still exists, by its
		// storage name until a reader writes to it.
		return e, true, nil
	}
	if err != nil {
		// A current member wrote it, so this is no junk to skip: storage that
		// loses part of it is hiding an environment.
		return e, false, trustedUnreadableError{err}
	}
	e.name = r.content[environment.NameKey]
	e.own = e.name
	e.deleted = r.content[environment.DeletedKey] != ""
	s.rememberName(resource, refs, e.name, e.deleted)
	return e, true, nil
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
		if !environment.ValidName(e.name) {
			e.name = "env-" + shortID(strings.TrimPrefix(e.resource, environment.ResourcePrefix))
			if e.resource == environment.ResourcePrefix+environment.DefaultName {
				e.name = environment.DefaultName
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
			e.name += "-" + shortID(strings.TrimPrefix(e.resource, environment.ResourcePrefix))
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
