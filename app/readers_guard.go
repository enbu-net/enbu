package app

import (
	"context"
	"slices"
	"strings"

	"github.com/enbu-net/enbu/pkg/apperr"
	"github.com/enbu-net/enbu/pkg/environment"
	"github.com/enbu-net/enbu/pkg/policy"
	"github.com/enbu-net/enbu/pkg/storage"
	"github.com/enbu-net/enbu/pkg/wsp"
)

// requireReaders refuses a Control change after which nobody may read an
// environment that somebody may read now. Its key would be wrapped for no
// device, so its secrets would be lost for good, and with the default policy
// nobody could give the role back. Like requireAdmin, it guards what the app
// publishes; a policy may still allow such a Control.
func (s *session) requireReaders(ctx context.Context, next *wsp.Control) error {
	before, err := s.decisionAt(s.head)
	if err != nil {
		return err
	}
	after, err := next.Decision()
	if err != nil {
		return wspError(err)
	}
	resources, err := s.guardedResources(ctx, next)
	if err != nil {
		return err
	}
	for _, r := range resources {
		if len(before.Readers(r)) != 0 && len(after.Readers(r)) == 0 && !s.holdsNothing(ctx, r) {
			return apperr.New(apperr.CodeNoReaderLeft, "the change leaves an environment nobody can read", apperr.Params{
				"name": s.environmentLabel(ctx, next, r),
			})
		}
	}
	return nil
}

// guardedResources are the environments whose readers a change must keep:
// every one either Control lists, every one this device accepted, and, when
// storage holds an environment the new Control does not list, the unlisted
// ones, which the policy answers for together.
func (s *session) guardedResources(ctx context.Context, next *wsp.Control) ([]string, error) {
	var out []string
	listed := map[string]bool{}
	for _, e := range slices.Concat(s.head.Envs, next.Envs) {
		out = append(out, e.Resource)
	}
	for _, e := range next.Envs {
		listed[storage.StateScope(s.workspace, e.Resource)] = true
	}
	accepted, err := s.cps.Resources()
	if err != nil {
		return nil, err
	}
	for _, r := range accepted {
		if strings.HasPrefix(r, environment.ResourcePrefix) {
			out = append(out, r)
		}
	}
	scopes, err := s.store.Scopes(ctx)
	if err != nil {
		return nil, storageError(err)
	}
	if slices.ContainsFunc(scopes, func(scope string) bool { return !listed[scope] }) {
		out = append(out, policy.UnlistedEnv)
	}
	slices.Sort(out)
	return slices.Compact(out), nil
}

// environmentLabel names resource for a message: its name when this device
// knows it, else the resource itself. For the unlisted environments it is
// the first one known by name that next does not list.
func (s *session) environmentLabel(ctx context.Context, next *wsp.Control, resource string) string {
	if s.loadEnvironments(ctx) == nil {
		for _, name := range s.cfg.EnvironmentNames() {
			r := s.resource(name)
			if _, listed := next.Env(r); r == resource || resource == policy.UnlistedEnv && !listed {
				return name
			}
		}
	}
	return resource
}

// holdsNothing reports whether resource has nothing left to lose: no
// revision, or only the cleared tombstone a purge leaves with nothing kept
// below it. A tombstone over history (a plain delete) still guards it, since
// the revisions under it stay readable. A device that cannot tell (it may not
// read the environment, or reading fails) guards it.
func (s *session) holdsNothing(ctx context.Context, resource string) bool {
	if resource == policy.UnlistedEnv {
		return false
	}
	r, err := s.readResource(ctx, resource, false)
	if IsNotFoundError(err) {
		return true
	}
	if err != nil || len(r.heads) != 1 || !r.content.Deleted() || len(r.content) != len(environment.Content{environment.NameKey: "", environment.DeletedKey: ""}) {
		return false
	}
	head := r.heads[0]
	return len(head.Parents) == 0 || slices.Contains(r.view.Compacted.Floors, head.Digest)
}
