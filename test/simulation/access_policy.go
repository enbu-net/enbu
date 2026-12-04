package simulation

import (
	"context"
	"fmt"
	"slices"

	"github.com/enbu-net/enbu/app"
	"github.com/enbu-net/enbu/pkg/apperr"
	"github.com/enbu-net/enbu/pkg/policy"
)

// AccessPolicy drives the role and policy operations: the default policy's
// roles, restricting an environment to chosen members, giving a role on it,
// a member trying to change who may see it, and reading, checking and
// replacing the policy.
func (w *World) AccessPolicy(ctx context.Context) error {
	a, b := w.Devices[0].App, w.Devices[1].App
	bob := w.Devices[1].ID
	roles, err := a.ListRoles(ctx)
	if err != nil {
		return err
	}
	var names []string
	for _, r := range roles {
		names = append(names, r.Name)
	}
	slices.Sort(names)
	if !slices.Equal(names, []string{"admin", "editor", "member", "viewer"}) {
		return fmt.Errorf("default policy roles = %v", names)
	}
	if err := requireCode(b.RestrictEnvironment(ctx, "default", true), apperr.CodeAccessDenied); err != nil {
		return fmt.Errorf("a member restricted an environment: %w", err)
	}
	if err := a.RestrictEnvironment(ctx, "default", true); err != nil {
		return err
	}
	resource, err := w.resourceOf(ctx, a, "default")
	if err != nil {
		return err
	}
	if err := w.requireRole(ctx, a, w.Devices[0].ID, "editor", resource, true); err != nil {
		return fmt.Errorf("restricting did not keep the admin reading: %w", err)
	}
	if err := a.SetRole(ctx, bob, "viewer", "default", true); err != nil {
		return err
	}
	if err := w.requireRole(ctx, b, bob, "viewer", resource, true); err != nil {
		return err
	}
	if err := requireCode(b.SetRole(ctx, bob, "editor", "default", true), apperr.CodeAccessDenied); err != nil {
		return fmt.Errorf("a viewer made itself an editor: %w", err)
	}
	// The default policy lets nobody give a role it does not declare.
	if err := requireCode(a.SetRole(ctx, bob, "nobody", "", true), apperr.CodeAccessDenied); err != nil {
		return fmt.Errorf("an undeclared role was given: %w", err)
	}
	// Several role changes are one Control change.
	swap := []app.RoleChange{{Role: "viewer", On: false}, {Role: "editor", On: true}}
	if err := a.SetRoles(ctx, bob, "default", swap); err != nil {
		return err
	}
	if err := w.requireRole(ctx, a, bob, "viewer", resource, false); err != nil {
		return err
	}
	if err := w.requireRole(ctx, b, bob, "editor", resource, true); err != nil {
		return err
	}
	if err := a.SetRole(ctx, bob, "editor", "default", false); err != nil {
		return err
	}
	if err := a.RestrictEnvironment(ctx, "default", false); err != nil {
		return err
	}
	source, err := b.Policy(ctx)
	if err != nil {
		return err
	}
	if string(source) != string(policy.DefaultSource()) {
		return fmt.Errorf("the workspace policy is not the default one")
	}
	change, err := a.CheckPolicy(ctx, source)
	if err != nil {
		return err
	}
	if len(change.Gained) != 0 || len(change.Lost) != 0 {
		return fmt.Errorf("checking the same policy changes access: %+v", change)
	}
	if _, err := a.CheckPolicy(ctx, []byte("package enbu\nnot rego")); err == nil {
		return fmt.Errorf("a policy that does not compile was accepted")
	}
	if err := requireCode(func() error { _, e := b.SetPolicy(ctx, source); return e }(), apperr.CodeAccessDenied); err != nil {
		return fmt.Errorf("a member replaced the policy: %w", err)
	}
	if _, err := a.SetPolicy(ctx, source); err != nil {
		return err
	}
	return w.Check(ctx, "default")
}

func (w *World) resourceOf(ctx context.Context, a *app.App, name string) (string, error) {
	envs, err := a.ListEnvironments(ctx)
	if err != nil {
		return "", err
	}
	for _, e := range envs {
		if e.Name == name {
			id := e.Incarnation
			if id == "" {
				id = e.Name
			}
			return "secrets/" + id, nil
		}
	}
	return "", fmt.Errorf("no environment %q", name)
}

func (w *World) requireRole(ctx context.Context, a *app.App, device, role, env string, want bool) error {
	members, err := a.ListMembers(ctx)
	if err != nil {
		return err
	}
	for _, m := range members {
		if m.DeviceID != device {
			continue
		}
		got := slices.Contains(m.Roles, app.RoleBinding{Role: role, Env: env})
		if got != want {
			return fmt.Errorf("%s has %s on %s: %v, want %v", device, role, env, got, want)
		}
		return nil
	}
	return fmt.Errorf("%s is not a member", device)
}
