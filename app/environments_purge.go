package app

import (
	"context"
	"fmt"
	"uuid"

	"github.com/enbu-net/enbu/pkg/apperr"
	"github.com/enbu-net/enbu/pkg/config"
	"github.com/enbu-net/enbu/pkg/environment"
	"github.com/enbu-net/enbu/pkg/policy"
	"github.com/enbu-net/enbu/pkg/storage"
)

// purge deletes the revisions of resource for good. It takes over s, opened by
// openPurgeSession. A revision that keeps only the name and the deleted mark
// replaces the rest, and a compaction removes everything older, so devices
// that read the environment before accept that it is gone instead of
// reporting a rollback.
//
// Once the tombstone is published the environment is off the list, so a
// failed compaction cannot be retried by name: the error names the
// incarnation PurgeIncarnation finishes the job with.
func (a *App) purge(ctx context.Context, s *session, resource, name, incarnation string) (int, error) {
	if err := s.mayDelete(resource); err != nil {
		s.Close()
		return 0, err
	}
	if !storage.CanDelete(s.store) {
		s.Close()
		return 0, apperr.New(apperr.CodeInvalidArgument, msgCannotDelete, nil)
	}
	incomplete := func(err error) error {
		return apperr.Wrap(apperr.CodePurgeIncomplete,
			fmt.Sprintf("environment %q was deleted, but its stored revisions remain", name), err,
			apperr.Params{paramName: name, "incarnation": incarnation})
	}
	for attempt := 0; ; attempt++ {
		if _, err := a.changeResource(ctx, s, a.openSession, writeRequest{resource: resource, op: OpRemove, change: func(content environment.Content) error {
			clear(content)
			content.MarkDeleted(name)
			return nil
		}, overwrite: true}); err != nil {
			if attempt > 0 {
				return 0, incomplete(err)
			}
			return 0, err
		}
		var err error
		if s, err = a.openPurgeSession(ctx); err != nil {
			return 0, incomplete(err)
		}
		result, err := s.compactResource(ctx, resource, 1, true)
		if err == nil {
			s.Close()
			return result.Deleted, nil
		}
		if !apperr.Is(err, apperr.CodeConflict) || attempt == purgeRetries {
			s.Close()
			return 0, incomplete(err)
		}
		// A write that raced the tombstone left a second head: lay the
		// tombstone over both and compact again.
	}
}

// purgeRetries is how many more times a purge lays its tombstone over a
// write that raced it before it reports purge_incomplete.
const purgeRetries = 3

// PurgeIncarnation deletes the stored revisions of an environment that was
// deleted without --purge. The incarnation is the one switch --delete printed.
// An incarnation that a listed environment still uses is refused.
func (a *App) PurgeIncarnation(ctx context.Context, incarnation string) (deleted int, err error) {
	defer apperr.NormalizeInto(&err)
	if _, perr := uuid.Parse(incarnation); perr != nil {
		return 0, apperr.New(apperr.CodeInvalidArgument, "an incarnation is a UUID", nil)
	}
	s, err := a.openPurgeSession(ctx)
	if err != nil {
		return 0, err
	}
	if err := s.loadEnvironments(ctx); err != nil {
		s.Close()
		return 0, err
	}
	resource := environment.ResourcePrefix + incarnation
	if err := s.mayDelete(resource); err != nil {
		s.Close()
		return 0, err
	}
	if err := checkPurgeResource(s.cfg, resource, ""); err != nil {
		s.Close()
		return 0, err
	}
	name := ""
	for _, e := range s.catalog {
		if e.resource == resource {
			name = e.name
		}
	}
	if name == "" {
		s.Close()
		return 0, apperr.New(apperr.CodeInvalidArgument, "storage holds no environment with this incarnation", nil)
	}
	return a.purge(ctx, s, resource, name, incarnation)
}

func checkPurgeResource(cfg *config.ProjectConfig, resource, except string) error {
	for _, name := range cfg.EnvironmentNames() {
		if name != except && cfg.Resource(name) == resource {
			return apperr.New(apperr.CodeInvalidArgument, "an environment still uses this storage resource", apperr.Params{paramName: name})
		}
	}
	return nil
}

// openPurgeSession opens a session for deleting stored revisions. Before
// anything is deleted, mayDelete checks that the policy lets this device
// compact and write the resource: deleting is not a right that writing to
// storage gives, while a compaction record can change the effective content.
// A backend that cannot delete fails the first deletion, before anything is
// gone.
//
// Callers check mayDelete on the resource a name stands for before they say
// whether the name exists, so a device without the right learns nothing
// about which environments exist from the error it gets.
func (a *App) openPurgeSession(ctx context.Context) (*session, error) {
	return a.openSession(ctx)
}

// mayDelete fails unless the policy lets this device remove stored revisions
// of resource and change its effective content.
func (s *session) mayDelete(resource string) error {
	const denied = "only a workspace admin can delete stored revisions"
	target := policy.Target{Env: resource}
	if err := s.require(policy.HistoryCompact, target, denied); err != nil {
		return err
	}
	if err := s.requireWrite(resource); err != nil {
		return err
	}
	ok, err := s.head.AllowsCompaction(s.self(), resource)
	if err != nil {
		return wspError(err)
	}
	if !ok {
		return apperr.New(apperr.CodeAccessDenied, denied, nil)
	}
	return nil
}
