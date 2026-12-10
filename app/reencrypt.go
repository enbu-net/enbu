package app

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/enbu-net/enbu/pkg/apperr"
	"github.com/enbu-net/enbu/pkg/environment"
	"github.com/enbu-net/enbu/pkg/protocol"
	"github.com/enbu-net/enbu/pkg/signing"
	"github.com/enbu-net/enbu/pkg/storage"
	"github.com/enbu-net/enbu/pkg/wsp"
	"github.com/opencontainers/go-digest"
)

// reencryptAll brings every environment this device may read up to date with
// the current Control: the ones enbu.toml names and any other storage holds,
// so an environment another member created, whose enbu.toml this device has
// not pulled, does not keep a key a removed reader holds. An environment whose
// readers changed gets a new key wrapped for exactly them; nothing is
// re-encrypted, since new readers reach the history through the key chain.
// Only a head a current writer did not sign is published again, under this
// device's signature, so the others keep reading it (a removed member's last
// write). An environment this device may not read is left to its readers,
// whose next write replaces its key.
func (a *App) reencryptAll(ctx context.Context, removal *memberRemoval) error {
	s, err := a.openSession(ctx)
	if err != nil {
		return err
	}
	targets, unexamined, err := s.environmentResources(ctx)
	s.Close()
	if err != nil {
		return err
	}
	// Keep going after a failure: every environment left behind stays encrypted
	// for the old recipient set, and the error should name all of them.
	var errs []error
	if unexamined > 0 {
		errs = append(errs, fmt.Errorf("storage holds %d more scopes than the %d examined; environments among them were not re-encrypted", unexamined, a.Limits.examinedScopes()))
	}
	for _, t := range targets {
		s, err := a.openSession(ctx)
		if err == nil {
			var ok bool
			if ok, err = s.canRead(t.resource); err != nil || !ok {
				s.Close()
				if err == nil {
					continue
				}
			}
		}
		if err == nil {
			var check func(*session, *wsp.StateView) error
			if removal != nil {
				check = func(s *session, view *wsp.StateView) error {
					return s.checkRemovalRace(t, view, removal)
				}
			}
			// errNoChange publishes only a new key when the readers changed,
			// so running this again (a retried approve or remove) finishes
			// only what is left.
			_, err = a.changeResource(ctx, s, a.openSession, writeRequest{resource: t.resource, op: OpSync, check: check, change: func(environment.Content) error { return errNoChange }})
			if apperr.Is(err, apperr.CodeEditConflict) {
				err = a.rekeyConflicted(ctx, t.resource, check)
			}
		}
		if err != nil {
			errs = append(errs, fmt.Errorf("re-encrypting %s: %w", t.name, err))
		}
	}
	if len(errs) > 0 {
		return errors.Join(errs...)
	}
	return nil
}

// rekeyConflicted replaces only the key of resource, whose heads conflict, so
// nothing can be written to it until someone resolves them: the resolution is
// then sealed with a key no removed reader holds. A conflict must not stop
// the access change, nor the operation that joined a fork, which the admin
// may be running to resolve that very conflict.
func (a *App) rekeyConflicted(ctx context.Context, resource string, check func(*session, *wsp.StateView) error) error {
	s, err := a.openSession(ctx)
	if err != nil {
		return err
	}
	defer s.Close()
	if check != nil {
		// A removal still reports a write the removed device raced in,
		// conflicting or not.
		view, err := s.loadResource(ctx, resource)
		if err != nil {
			return err
		}
		if err := check(s, view); err != nil {
			return err
		}
	}
	_, err = s.ensureKeys(ctx, resource)
	return err
}

// headCurrent reports whether h needs no taking over: its author is a current
// member the policy lets write it, so every member keeps trusting it.
func (s *session) headCurrent(h *wsp.VerifiedState) (bool, error) {
	if member := wsp.AuthorIsCurrent(s.view, s.head, h) == nil; !member {
		return false, nil
	}
	return s.authorMayWrite(h)
}

// keysCurrent reports whether resource has a key wrapped for exactly the
// devices the current policy lets read it, from a current member. A resource
// with no key yet has nothing to replace.
func (s *session) keysCurrent(ctx context.Context, resource string) (bool, error) {
	readers, err := s.readers(resource)
	if err != nil {
		return false, err
	}
	in, err := s.keyInput(ctx, resource, readers, false)
	if err != nil {
		return false, err
	}
	return protocol.KeysCurrent(in), nil
}

// ensureKeys replaces the key of resource when it is not current and this
// device may read it, and reports whether it published a new one.
func (s *session) ensureKeys(ctx context.Context, resource string) (bool, error) {
	current, err := s.keysCurrent(ctx, resource)
	if err != nil || current {
		return false, err
	}
	if ok, err := s.canRead(resource); err != nil || !ok {
		return false, err
	}
	// No head is current, so this publishes a new key.
	if _, _, err := s.writeKeys(ctx, resource); err != nil {
		return false, err
	}
	return true, nil
}

type memberRemoval struct {
	device signing.DeviceID
	// before is the Control head the removal was published on. Only a head
	// that Control still trusted can have raced the removal: one an earlier
	// change already set aside stays set aside without review.
	before digest.Digest
	// quarantined lists trusted current revisions set aside before publication
	// because their author made the resource exceed a merge bound.
	quarantined map[string][]digest.Digest
}

type removalWriteRaceError struct {
	resource string
	revision digest.Digest
}

func (e *removalWriteRaceError) Error() string {
	return fmt.Sprintf("unaccepted revision %s in %s", e.revision, e.resource)
}

// checkRemovalRace reports the removed member's heads the removal did not
// vouch for (Control.Takeovers): revisions that landed after the admin listed
// the heads. Every reader sets them aside, so stop the automatic rewrite and
// name them for review instead of losing them silently.
func (s *session) checkRemovalRace(target environmentResource, view *wsp.StateView, removal *memberRemoval) error {
	if err := checkRemovalMetadata(view); err != nil {
		return err
	}
	var races []error
	reported := map[digest.Digest]bool{}
	for _, rev := range removal.quarantined[target.resource] {
		races = append(races, &removalWriteRaceError{resource: target.resource, revision: rev})
		reported[rev] = true
	}
	for _, head := range view.Heads {
		if reported[head.Digest] || head.Author != removal.device || !view.Compacted.AboveFloors(view.Graph, head.Digest) {
			continue
		}
		vouched, err := s.vouched(view, head)
		if err != nil {
			return err
		}
		if vouched {
			continue
		}
		mayWrite, err := s.mayWriteBetween(head.Control, removal.before, head.Author, head.Resource)
		if err != nil {
			return err
		}
		if mayWrite {
			races = append(races, &removalWriteRaceError{resource: target.resource, revision: head.Digest})
		}
	}
	return errors.Join(races...)
}

// maxResourceProbes bounds how many revisions of one listed scope are read to
// learn which resource it holds.
const maxResourceProbes = 16

type environmentResource struct {
	name     string // the environment's name, or the resource when enbu.toml lacks it
	resource string
}

// environmentResources lists the environments storage names, then any other
// environment resource storage holds a trusted revision of. A scope that holds only
// revisions from non-members is skipped: anyone able to write to storage can
// make one, and it has no content to re-encrypt. At most Limits.ExaminedScopes
// unlisted scopes are examined; unexamined counts the rest.
func (s *session) environmentResources(ctx context.Context) (out []environmentResource, unexamined int, err error) {
	known := map[string]bool{}
	// The names are only for reports, and a resource this device cannot
	// decrypt still needs re-encrypting, so a list that fails is not fatal.
	if s.loadEnvironments(ctx) == nil {
		for _, env := range s.cfg.EnvironmentNames() {
			r := s.resource(env)
			out = append(out, environmentResource{name: env, resource: r})
			known[storage.StateScope(s.workspace, r)] = true
		}
	}
	// The environments the Control registers (a restricted one among them,
	// which this device may not read and so finds under no name) are
	// examined whatever storage lists besides.
	for _, e := range s.head.Envs {
		if scope := storage.StateScope(s.workspace, e.Resource); !known[scope] {
			out = append(out, environmentResource{name: e.Resource, resource: e.Resource})
			known[scope] = true
		}
	}
	// So is every resource this device accepted, a deleted one among them:
	// the names above leave deleted environments out, and a head of one
	// still needs taking over.
	accepted, err := s.cps.Resources()
	if err != nil {
		return nil, 0, err
	}
	for _, r := range accepted {
		if scope := storage.StateScope(s.workspace, r); strings.HasPrefix(r, environment.ResourcePrefix) && !known[scope] {
			out = append(out, environmentResource{name: r, resource: r})
			known[scope] = true
		}
	}
	scopes, err := s.store.Scopes(ctx)
	if err != nil {
		return nil, 0, storageError(err)
	}
	examined := 0
	for _, scope := range scopes {
		if known[scope] {
			continue
		}
		if examined >= s.app.Limits.examinedScopes() {
			unexamined++
			continue
		}
		examined++
		resource, err := s.scopeResource(ctx, scope)
		if err != nil {
			return nil, 0, err
		}
		if resource == "" {
			continue
		}
		trusted, err := s.hasTrustedHead(ctx, resource)
		if err != nil {
			return nil, 0, err
		}
		if trusted {
			out = append(out, environmentResource{name: resource, resource: resource})
		}
	}
	return out, unexamined, nil
}

// scopeResource learns which environment resource of this workspace a listed scope
// holds, from the first revision that names one. The scope is derived from the
// workspace and resource, so a revision naming another resource cannot claim
// this scope. It returns "" when no revision says.
func (s *session) scopeResource(ctx context.Context, scope string) (string, error) {
	revs, err := s.store.Discover(ctx, storage.KindState, scope)
	if err != nil {
		return "", storageError(err)
	}
	for i, rev := range revs {
		if i >= maxResourceProbes {
			break
		}
		head, err := s.store.FetchHead(ctx, storage.KindState, scope, rev)
		if errors.Is(err, storage.ErrNotFound) || errors.Is(err, storage.ErrCorrupt) {
			// A read racing the write, or a damaged reply, looks the
			// same as junk once; ask again before passing it by.
			head, err = s.store.FetchHead(ctx, storage.KindState, scope, rev)
		}
		if errors.Is(err, storage.ErrNotFound) || errors.Is(err, storage.ErrCorrupt) {
			continue
		}
		if err != nil {
			return "", storageError(err)
		}
		workspace, resource, err := wsp.StateResource(head)
		if err != nil || workspace != s.workspace || !strings.HasPrefix(resource, "secrets/") ||
			storage.StateScope(workspace, resource) != scope {
			continue
		}
		return resource, nil
	}
	if len(revs) > maxResourceProbes {
		return "", apperr.New(apperr.CodeInvalidArgument, "a storage scope could not be identified: it holds too many revisions that do not belong to this workspace", nil)
	}
	return "", nil
}

// hasTrustedHead reports whether resource has a head this device may read as
// current, the same test reading it applies.
func (s *session) hasTrustedHead(ctx context.Context, resource string) (bool, error) {
	sv, err := wsp.LoadStates(ctx, s.store, s.view, s.workspace, resource)
	if err != nil {
		return false, wspError(err)
	}
	heads, err := s.trustedHeads(sv)
	return len(heads) > 0, err
}
