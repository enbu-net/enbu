package simulation

import (
	"bytes"
	"context"
	"fmt"
	"reflect"
	"slices"

	"github.com/enbu-net/enbu/app"

	"github.com/enbu-net/enbu/pkg/apperr"
	"github.com/enbu-net/enbu/pkg/policy"
	"github.com/enbu-net/enbu/pkg/wsp"
)

// AccessRaces are two admins changing roles, an environment's restriction or
// the policy at once. Each must end in the 3-way merge wsp.Merge defines, and
// in every case the result must keep someone able to change the policy, give
// nobody a role neither side gave, and let nobody read a restricted
// environment without a role on it.
var AccessRaces = []string{
	"restrict-versus-view",
	"view-two",
	"revoke-versus-promote-env",
	"revoke-same",
	"policy-versus-role",
	"policy-two-different",
	"policy-two-same",
	"demote-versus-policy",
	"restrict-versus-remove-viewer",
}

// narrowerPolicy is the default policy without storage.migrate for admins.
func narrowerPolicy() []byte {
	return bytes.Replace(policy.DefaultSource(), []byte(`{"member.approve", "policy.change", "storage.migrate"}`), []byte(`{"member.approve", "policy.change"}`), 1)
}

// otherPolicy decides like the default policy but has other bytes.
func otherPolicy() []byte {
	return append(bytes.Clone(policy.DefaultSource()), []byte("\n# another revision\n")...)
}

func (w *World) AccessRace(ctx context.Context, kind string) error {
	ctx = wsp.WithSerialHeadReads(ctx)
	a, b := w.Devices[0].App, w.Devices[1].App
	d2, d3 := w.Devices[2].ID, w.Devices[3].ID
	if err := a.AddVariable(ctx, app.Env("default"), "", "ACKNOWLEDGED", "kept"); err != nil {
		return err
	}
	w.Model["default"]["ACKNOWLEDGED"] = "kept"
	if err := a.SetRole(ctx, w.Devices[1].ID, "admin", "", true); err != nil {
		return err
	}
	resource, err := w.resourceOf(ctx, a, "default")
	if err != nil {
		return err
	}
	// Some races start from a restricted environment: a and b edit it, d2
	// views it.
	restrictedBefore := kind != "restrict-versus-view" && kind != "restrict-versus-remove-viewer" && kind != "policy-versus-role" && kind != "policy-two-different" && kind != "policy-two-same" && kind != "demote-versus-policy"
	if restrictedBefore {
		if err := a.RestrictEnvironment(ctx, "default", true); err != nil {
			return err
		}
		if err := a.SetRole(ctx, w.Devices[1].ID, "editor", "default", true); err != nil {
			return err
		}
		if err := a.SetRole(ctx, d2, "viewer", "default", true); err != nil {
			return err
		}
	}
	if kind == "restrict-versus-remove-viewer" {
		if err := a.SetRole(ctx, d2, "viewer", "default", true); err != nil {
			return err
		}
	}
	if err := w.Check(ctx, "default"); err != nil {
		return err
	}
	base, err := w.roleSets(ctx)
	if err != nil {
		return err
	}
	expected := cloneRoleSets(base)
	set := func(device, role, env string, on bool) {
		key := roleKey(role, env)
		roles := slices.DeleteFunc(expected[device], func(r string) bool { return r == key })
		if on {
			roles = append(roles, key)
			slices.Sort(roles)
		}
		expected[device] = roles
	}
	expectedPolicy := policy.DefaultSource()
	expectRestricted := restrictedBefore
	var left, right func(int) error
	switch kind {
	case "restrict-versus-view":
		// Restricting keeps its author an editor; d2's viewer role, given on
		// the other side, survives and lets d2 keep reading.
		left = func(int) error { return a.RestrictEnvironment(ctx, "default", true) }
		right = func(int) error { return b.SetRole(ctx, d2, "viewer", "default", true) }
		expectRestricted = true
		set(w.Devices[0].ID, "editor", resource, true)
		set(d2, "viewer", resource, true)
	case "view-two":
		left = func(int) error { return a.SetRole(ctx, d3, "viewer", "default", true) }
		right = func(int) error { return b.SetRole(ctx, d3, "editor", "default", true) }
		set(d3, "viewer", resource, true)
		set(d3, "editor", resource, true)
	case "revoke-versus-promote-env":
		left = func(int) error { return a.SetRole(ctx, d2, "viewer", "default", false) }
		right = func(int) error { return b.SetRole(ctx, d2, "editor", "default", true) }
		set(d2, "viewer", resource, false)
		set(d2, "editor", resource, true)
	case "revoke-same":
		left = func(int) error { return a.SetRole(ctx, d2, "viewer", "default", false) }
		right = func(int) error { return b.SetRole(ctx, d2, "viewer", "default", false) }
		set(d2, "viewer", resource, false)
	case "policy-versus-role":
		left = func(int) error { _, e := a.SetPolicy(ctx, narrowerPolicy()); return e }
		right = func(int) error { return b.SetRole(ctx, d2, "admin", "", true) }
		expectedPolicy = narrowerPolicy()
		set(d2, "admin", "", true)
	case "policy-two-different":
		// The branches disagree, so the base policy stays.
		left = func(int) error { _, e := a.SetPolicy(ctx, narrowerPolicy()); return e }
		right = func(int) error { _, e := b.SetPolicy(ctx, otherPolicy()); return e }
	case "policy-two-same":
		left = func(int) error { _, e := a.SetPolicy(ctx, narrowerPolicy()); return e }
		right = func(int) error { _, e := b.SetPolicy(ctx, narrowerPolicy()); return e }
		expectedPolicy = narrowerPolicy()
	case "demote-versus-policy":
		// b's branch is discarded: a took away the admin role b used.
		left = func(int) error { return a.SetRole(ctx, w.Devices[1].ID, "admin", "", false) }
		right = func(int) error { _, e := b.SetPolicy(ctx, narrowerPolicy()); return e }
		set(w.Devices[1].ID, "admin", "", false)
	case "restrict-versus-remove-viewer":
		left = func(int) error { return a.RestrictEnvironment(ctx, "default", true) }
		right = func(int) error { return b.SetRole(ctx, d2, "viewer", "default", false) }
		expectRestricted = true
		set(w.Devices[0].ID, "editor", resource, true)
		set(d2, "viewer", resource, false)
	default:
		return fmt.Errorf("unknown access race %s", kind)
	}
	results, err := w.runBatch(ctx, "publish", []func(int) error{left, right})
	if err != nil {
		return err
	}
	for _, result := range results {
		if code := ErrorCode(result); code != "" && code != string(apperr.CodeControlForked) {
			return fmt.Errorf("access race %s: %w", kind, result)
		}
	}
	// An ordinary operation of a, which may change the policy in every
	// head, joins any fork.
	if _, err := a.ListVariables(ctx, "default", ""); err != nil {
		return err
	}
	actual, err := w.roleSets(ctx)
	if err != nil {
		return err
	}
	if err := w.Tape.Observe("access-race", []any{kind, expected}, actual); err != nil {
		return err
	}
	if !reflect.DeepEqual(actual, expected) {
		return fmt.Errorf("access race %s: roles %v, want %v", kind, actual, expected)
	}
	if err := w.accessInvariants(ctx, kind, expectedPolicy, expectRestricted); err != nil {
		return err
	}
	return w.Check(ctx, "default")
}

// accessInvariants are what every access race must keep, whatever the merge.
func (w *World) accessInvariants(ctx context.Context, kind string, wantPolicy []byte, wantRestricted bool) error {
	a := w.Devices[0].App
	source, err := a.Policy(ctx)
	if err != nil {
		return err
	}
	if !bytes.Equal(source, wantPolicy) {
		return fmt.Errorf("access race %s: the merged policy is not the expected one", kind)
	}
	members, err := a.ListMembers(ctx)
	if err != nil {
		return err
	}
	// Lockout guard: someone can still manage the workspace.
	manager := false
	for _, m := range members {
		manager = manager || m.ManagesMembers
	}
	if !manager {
		return fmt.Errorf("access race %s: nobody can manage the workspace", kind)
	}
	envs, err := a.ListEnvironments(ctx)
	if err != nil {
		return err
	}
	restricted := false
	for _, e := range envs {
		if e.Name == "default" {
			restricted = e.Restricted
		}
	}
	if restricted != wantRestricted {
		return fmt.Errorf("access race %s: default restricted = %v, want %v", kind, restricted, wantRestricted)
	}
	// Every device agrees on the merged roles once it reads again.
	want, err := w.roleSets(ctx)
	if err != nil {
		return err
	}
	for i, d := range w.Devices[1:] {
		got, err := w.roleSetsOf(ctx, i+1)
		if err != nil {
			return fmt.Errorf("access race %s: device %s: %w", kind, d.ID, err)
		}
		if !reflect.DeepEqual(got, want) {
			return fmt.Errorf("access race %s: device %s sees roles %v, a sees %v", kind, d.ID, got, want)
		}
	}
	return nil
}

func roleKey(role, env string) string {
	if env == "" {
		return role
	}
	return role + "@" + env
}

func (w *World) roleSets(ctx context.Context) (map[string][]string, error) {
	return w.roleSetsOf(ctx, 0)
}

func (w *World) roleSetsOf(ctx context.Context, device int) (map[string][]string, error) {
	members, err := w.Devices[device].App.ListMembers(ctx)
	if err != nil {
		return nil, err
	}
	out := map[string][]string{}
	for _, m := range members {
		roles := []string{}
		for _, r := range m.Roles {
			roles = append(roles, roleKey(r.Role, r.Env))
		}
		slices.Sort(roles)
		out[m.DeviceID] = roles
	}
	return out, nil
}

func cloneRoleSets(in map[string][]string) map[string][]string {
	out := map[string][]string{}
	for k, v := range in {
		out[k] = slices.Clone(v)
	}
	return out
}
