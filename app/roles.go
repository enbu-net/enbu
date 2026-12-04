package app

import (
	"bytes"
	"context"
	"slices"

	"github.com/enbu-net/enbu/pkg/apperr"
	"github.com/enbu-net/enbu/pkg/policy"
	"github.com/enbu-net/enbu/pkg/signing"
	"github.com/enbu-net/enbu/pkg/wsp"
)

// restrictedLabel is the label the default policy reads: a restricted
// environment belongs only to its viewers and editors.
const restrictedLabel = "restricted"

// editorRole is the role of the default policy that reads and changes one
// environment.
const editorRole = "editor"

// RoleInfo is a role the workspace policy declares.
type RoleInfo struct {
	Name string `json:"name"`
	// Scope is "workspace" or "env": whether the role is given for the whole
	// workspace or for one environment.
	Scope       string            `json:"scope"`
	Title       map[string]string `json:"title"`
	Description map[string]string `json:"description"`
}

// RoleBinding is a role a member holds, for one environment when Env names
// it.
type RoleBinding struct {
	Role string `json:"role"`
	Env  string `json:"env,omitempty"`
}

// ListRoles returns the roles the workspace policy declares.
func (a *App) ListRoles(ctx context.Context) (roles []RoleInfo, err error) {
	defer apperr.NormalizeInto(&err)
	s, err := a.openControl(ctx)
	if err != nil {
		return nil, err
	}
	d, err := s.head.Decision()
	if err != nil {
		return nil, wspError(err)
	}
	for _, r := range d.Roles {
		roles = append(roles, RoleInfo{Name: r.Name, Scope: string(r.Scope), Title: r.Title, Description: r.Description})
	}
	return roles, nil
}

// RoleChange gives a role, or with On false takes it away.
type RoleChange struct {
	Role string `json:"role"`
	On   bool   `json:"on"`
}

// SetRole gives a member role, for the environment env when the policy scopes
// the role to one, or with on false takes it away. The policy decides who may.
func (a *App) SetRole(ctx context.Context, deviceID, role, env string, on bool) (err error) {
	defer apperr.NormalizeInto(&err)
	return a.SetRoles(ctx, deviceID, env, []RoleChange{{Role: role, On: on}})
}

// SetRoles makes changes to a member's roles, for the environment env when
// it names one, in one Control change: changes sent one after another would
// each re-encrypt, and changes sent at once would fork the Control.
func (a *App) SetRoles(ctx context.Context, deviceID, env string, changes []RoleChange) (err error) {
	defer apperr.NormalizeInto(&err)
	if len(changes) == 0 {
		return apperr.New(apperr.CodeInvalidArgument, "no role change", nil)
	}
	for _, ch := range changes {
		if !policy.ValidRoleName(ch.Role) {
			return apperr.New(apperr.CodeInvalidArgument, "invalid role name", nil)
		}
	}
	resource := ""
	if env != "" {
		if resource, err = a.environmentResource(ctx, env); err != nil {
			return err
		}
	}
	need := make([]policy.Request, 0, len(changes))
	for _, ch := range changes {
		action := policy.RoleUnassign
		if ch.On {
			action = policy.RoleAssign
		}
		need = append(need, policy.Request{Action: action, Target: policy.Target{Role: ch.Role, Env: resource}})
	}
	device := signing.DeviceID(deviceID)
	return a.changeMembers(ctx, false, nil, need, func(s *session, c *wsp.Control) error {
		if _, member := c.Principal(device); !member {
			return apperr.New(apperr.CodeInvalidArgument, msgNotMember, nil)
		}
		if resource != "" {
			*c = c.WithEnv(resource)
		}
		for _, ch := range changes {
			c.SetBinding(wsp.Binding{Device: device, Role: ch.Role, Env: resource}, ch.On)
		}
		return requireAdmin(c)
	})
}

// RestrictEnvironment labels env restricted, so in the default policy only its
// viewers and editors read it, or lifts the label. Restricting makes this
// device the environment's editor, so it keeps reading it.
func (a *App) RestrictEnvironment(ctx context.Context, env string, restricted bool) (err error) {
	defer apperr.NormalizeInto(&err)
	resource, err := a.environmentResource(ctx, env)
	if err != nil {
		return err
	}
	return a.changeMembers(ctx, false, nil, []policy.Request{{Action: policy.EnvConfigure, Target: policy.Target{Env: resource}}}, func(s *session, c *wsp.Control) error {
		*c = c.WithEnv(resource)
		e, _ := c.Env(resource)
		labels := slices.DeleteFunc(slices.Clone(e.Labels), func(l string) bool { return l == restrictedLabel })
		if restricted {
			labels = append(labels, restrictedLabel)
			c.SetBinding(wsp.Binding{Device: s.self(), Role: editorRole, Env: resource}, true)
		}
		c.SetLabels(resource, labels)
		return requireAdmin(c)
	})
}

// environmentResource resolves the name of a listed environment to its
// resource.
func (a *App) environmentResource(ctx context.Context, env string) (string, error) {
	s, err := a.openCatalog(ctx)
	if err != nil {
		return "", err
	}
	defer s.Close()
	resolved, err := resolveEnvironment(s.cfg, env)
	if err != nil {
		return "", err
	}
	return s.resource(resolved.Name), nil
}

// environmentNames maps each resource the catalog lists to its name.
func (s *session) environmentNames() map[string]string {
	names := map[string]string{}
	for _, e := range s.catalog {
		if !e.deleted && !e.hidden {
			names[e.resource] = e.name
		}
	}
	return names
}

// Policy returns the source of the workspace policy.
func (a *App) Policy(ctx context.Context) (source []byte, err error) {
	defer apperr.NormalizeInto(&err)
	s, err := a.openControl(ctx)
	if err != nil {
		return nil, err
	}
	return bytes.Clone(s.head.Policy), nil
}

// Access is one thing a device may do under a policy, as a person reads it.
type Access struct {
	DeviceID    string `json:"device_id"`
	Fingerprint string `json:"fingerprint"`
	Name        string `json:"name,omitempty"`
	Action      string `json:"action"`
	// Env names the environment the action applies to, or its resource when
	// this device does not know its name.
	Env    string `json:"env,omitempty"`
	Device string `json:"device,omitempty"`
	Role   string `json:"role,omitempty"`
}

// PolicyChange is what replacing the workspace policy would change.
type PolicyChange struct {
	Gained []Access `json:"gained"`
	Lost   []Access `json:"lost"`
}

// CheckPolicy compiles source and reports who would gain or lose what if it
// replaced the workspace policy, without changing anything.
func (a *App) CheckPolicy(ctx context.Context, source []byte) (change *PolicyChange, err error) {
	defer apperr.NormalizeInto(&err)
	s, err := a.openCatalog(ctx)
	if err != nil {
		return nil, err
	}
	defer s.Close()
	return s.policyChange(source)
}

// SetPolicy replaces the workspace policy with source and returns what that
// changed, judged against the Control head the change was made on. The
// current policy decides who may.
func (a *App) SetPolicy(ctx context.Context, source []byte) (change *PolicyChange, err error) {
	defer apperr.NormalizeInto(&err)
	if _, err := policy.CompileProposed(ctx, source); err != nil {
		return nil, policyInvalid(err)
	}
	s, err := a.openCatalog(ctx)
	if err != nil {
		return nil, err
	}
	names := s.environmentNames()
	s.Close()
	err = a.changeMembers(ctx, false, nil, []policy.Request{{Action: policy.PolicyChange}}, func(_ *session, c *wsp.Control) error {
		var err error
		if change, err = policyChange(c, names, source); err != nil {
			return err
		}
		c.Policy = bytes.Clone(source)
		ok, err := c.Decides()
		if err != nil {
			return wspError(err)
		}
		if !ok {
			return apperr.New(apperr.CodeInvalidArgument, "the new policy must let someone change it", nil)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return change, nil
}

func (s *session) policyChange(source []byte) (*PolicyChange, error) {
	if _, err := policy.CompileProposed(context.Background(), source); err != nil {
		return nil, policyInvalid(err)
	}
	return policyChange(&s.head.Control, s.environmentNames(), source)
}

// policyChange reports who would gain or lose what if source replaced the
// policy of base; names maps resources to environment names for display.
func policyChange(base *wsp.Control, names map[string]string, source []byte) (*PolicyChange, error) {
	was, err := base.Decision()
	if err != nil {
		return nil, wspError(err)
	}
	next := *base
	next.Policy = source
	now, err := next.Decision()
	if err != nil {
		return nil, policyInvalid(err)
	}
	access := func(g policy.Grant) Access {
		id := signing.DeviceID(g.Device)
		p, _ := base.Principal(id)
		env := g.Target.Env
		if name, ok := names[env]; ok {
			env = name
		}
		out := Access{DeviceID: g.Device, Fingerprint: id.Fingerprint(), Name: p.Name, Action: string(g.Action), Env: env, Role: g.Target.Role}
		if g.Target.Device != "" {
			out.Device = signing.DeviceID(g.Target.Device).Fingerprint()
		}
		return out
	}
	change := &PolicyChange{Gained: []Access{}, Lost: []Access{}}
	for _, g := range now.Grants {
		if !was.Allowed(g.Device, g.Action, g.Target) {
			change.Gained = append(change.Gained, access(g))
		}
	}
	for _, g := range was.Grants {
		if !now.Allowed(g.Device, g.Action, g.Target) {
			change.Lost = append(change.Lost, access(g))
		}
	}
	return change, nil
}

// policyInvalid is the error for a policy that does not compile or evaluate.
// It names lines and Rego error codes only: the source can be a file passed
// by mistake, and the reason reaches terminals and logs.
func policyInvalid(err error) error {
	reason := "the policy is not a valid enbu policy: Rego v1 in package " + policy.Package + ", importing only rego.v1, defining allow_change, at most 64 KiB"
	if where := policy.Diagnostics(err); where != "" {
		reason = "the policy is not valid Rego (" + where + ")"
	}
	return apperr.Wrap(apperr.CodeInvalidArgument, reason, err, nil)
}
