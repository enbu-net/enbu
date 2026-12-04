package wsp

import (
	"errors"
	"slices"
	"strings"

	"github.com/enbu-net/enbu/pkg/policy"
	"github.com/enbu-net/enbu/pkg/signing"
)

const (
	// MaxEnvs bounds the environments a Control lists.
	MaxEnvs = 4096
	// MaxBindings bounds the role bindings a Control lists.
	MaxBindings = 16384
	// maxLabels bounds the labels of one environment.
	maxLabels = 16
)

// Binding gives a device a role, for the whole workspace or, with Env, for
// one environment. What a role allows is up to the policy.
type Binding struct {
	Device signing.DeviceID `cbor:"device"`
	Role   string           `cbor:"role"`
	Env    string           `cbor:"env,omitempty"`
}

// Env is an environment the Control knows: its resource, which never names
// the environment, and the labels its policy may look at. Storage sees both.
type Env struct {
	Resource string   `cbor:"resource"`
	Labels   []string `cbor:"labels,omitempty"` // sorted, unique
}

func compareBindings(a, b Binding) int {
	if c := strings.Compare(string(a.Device), string(b.Device)); c != 0 {
		return c
	}
	if c := strings.Compare(a.Role, b.Role); c != 0 {
		return c
	}
	return strings.Compare(a.Env, b.Env)
}

func compareEnvs(a, b Env) int { return strings.Compare(a.Resource, b.Resource) }

func sameEnv(a, b Env) bool { return a.Resource == b.Resource && slices.Equal(a.Labels, b.Labels) }

// Env returns the environment c lists for resource.
func (c *Control) Env(resource string) (Env, bool) {
	i, ok := slices.BinarySearchFunc(c.Envs, Env{Resource: resource}, compareEnvs)
	if !ok {
		return Env{}, false
	}
	return c.Envs[i], true
}

// HasRole reports whether c gives device role for the whole workspace.
func (c *Control) HasRole(device signing.DeviceID, role string) bool {
	return slices.Contains(c.Bindings, Binding{Device: device, Role: role})
}

// Roles returns the workspace-wide roles c gives device, sorted.
func (c *Control) Roles(device signing.DeviceID) []string {
	var out []string
	for _, b := range c.Bindings {
		if b.Device == device && b.Env == "" {
			out = append(out, b.Role)
		}
	}
	return out
}

// WithEnv returns c listing resource, unlabeled, unless it already does.
func (c *Control) WithEnv(resource string) Control {
	out := *c
	if _, ok := c.Env(resource); ok {
		return out
	}
	out.Envs = append(slices.Clone(c.Envs), Env{Resource: resource})
	slices.SortFunc(out.Envs, compareEnvs)
	return out
}

// Roster is what c's policy sees.
func (c *Control) Roster() policy.Roster {
	r := policy.Roster{Devices: []policy.Device{}, Bindings: []policy.Binding{}, Envs: []policy.Env{}}
	for _, p := range c.Principals {
		r.Devices = append(r.Devices, policy.Device{ID: string(p.ID), Name: p.Name})
	}
	for _, b := range c.Bindings {
		r.Bindings = append(r.Bindings, policy.Binding{Device: string(b.Device), Role: b.Role, Env: b.Env})
	}
	for _, e := range c.Envs {
		labels := e.Labels
		if labels == nil {
			labels = []string{}
		}
		r.Envs = append(r.Envs, policy.Env{ID: e.Resource, Labels: labels})
	}
	return r
}

// Decision is what c's policy allows for c's roster.
func (c *Control) Decision() (*policy.Decision, error) {
	p, err := compilePolicy(c.Policy)
	if err != nil {
		return nil, err
	}
	return evaluate(p, c.Roster())
}

// Allows reports whether c's policy lets device take action on target. An
// environment c does not list yet is answered as policy.UnlistedEnv:
// unlabeled, as it will be once the change that names it lists it.
func (c *Control) Allows(device signing.DeviceID, action policy.Action, target policy.Target) (bool, error) {
	d, err := c.Decision()
	if err != nil {
		return false, err
	}
	return d.Allowed(string(device), action, target), nil
}

func (c *Control) validateRoster() error {
	if n := len(c.Policy); n == 0 || n > policy.MaxSourceBytes {
		return invalid("control policy must be 1..%d bytes", policy.MaxSourceBytes)
	}
	if len(c.Envs) > MaxEnvs {
		return invalid("control lists more than %d environments", MaxEnvs)
	}
	for i, e := range c.Envs {
		if i > 0 && c.Envs[i-1].Resource >= e.Resource {
			return invalid("environments must be sorted by unique resource")
		}
		if err := e.validate(); err != nil {
			return err
		}
	}
	if len(c.Bindings) > MaxBindings {
		return invalid("control lists more than %d role bindings", MaxBindings)
	}
	for i, b := range c.Bindings {
		if i > 0 && compareBindings(c.Bindings[i-1], b) >= 0 {
			return invalid("role bindings must be sorted and unique")
		}
		if err := c.validateBinding(b); err != nil {
			return err
		}
	}
	for _, set := range c.Compactions {
		if _, ok := c.Env(set.Resource); !ok {
			return invalid("compactions name %s, which the control does not list", set.Resource)
		}
	}
	return nil
}

func (e Env) validate() error {
	if e.Resource == "" {
		return invalid("control lists an environment without a resource")
	}
	if len(e.Labels) > maxLabels {
		return invalid("environment %s has more than %d labels", e.Resource, maxLabels)
	}
	for _, l := range e.Labels {
		if !policy.ValidLabel(l) {
			return invalid("environment %s has an invalid label", e.Resource)
		}
	}
	return validSorted(e.Labels, nil, "labels")
}

// validateBinding checks that b names a principal, a valid role and, when it
// is scoped, an environment c lists.
func (c *Control) validateBinding(b Binding) error {
	if _, ok := c.Principal(b.Device); !ok {
		return invalid("role binding names %s, which is not a principal", b.Device)
	}
	if !policy.ValidRoleName(b.Role) {
		return invalid("role binding names an invalid role")
	}
	if b.Env == "" {
		return nil
	}
	if _, ok := c.Env(b.Env); !ok {
		return invalid("role binding names environment %s, which the control does not list", b.Env)
	}
	return nil
}

// RemovePrincipal removes id and the roles c gave it.
func (c *Control) RemovePrincipal(id signing.DeviceID) {
	c.Principals = slices.DeleteFunc(slices.Clone(c.Principals), func(p Principal) bool { return p.ID == id })
	c.Bindings = slices.DeleteFunc(slices.Clone(c.Bindings), func(b Binding) bool { return b.Device == id })
}

// SetBinding gives b, or with on false takes it away.
func (c *Control) SetBinding(b Binding, on bool) {
	bindings := slices.DeleteFunc(slices.Clone(c.Bindings), func(x Binding) bool { return x == b })
	if on {
		bindings = append(bindings, b)
		slices.SortFunc(bindings, compareBindings)
	}
	if len(bindings) == 0 {
		bindings = nil
	}
	c.Bindings = bindings
}

// Decides reports whether c's policy evaluates and lets someone change it. A
// Control that does not could never be changed again. An evaluation that ran
// out of time is an error, not an answer.
func (c *Control) Decides() (bool, error) {
	_, err := decideControl(c)
	if errors.Is(err, ErrInvalid) {
		return false, nil
	}
	return err == nil, err
}

// SetLabels makes labels the labels of resource, which c must list.
func (c *Control) SetLabels(resource string, labels []string) {
	labels = slices.Clone(labels)
	slices.Sort(labels)
	labels = slices.Compact(labels)
	if len(labels) == 0 {
		labels = nil
	}
	envs := cloneEnvs(c.Envs)
	for i := range envs {
		if envs[i].Resource == resource {
			envs[i].Labels = labels
		}
	}
	c.Envs = envs
}
