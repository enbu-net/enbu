package policy

import (
	"errors"
	"fmt"
	"slices"
)

// Action is something a device may be allowed to do. The list is fixed by
// enbu; a policy decides who may take each action, never what one means.
type Action string

const (
	EnvRead        Action = "env.read"        // receive the environment's key
	EnvWrite       Action = "env.write"       // publish revisions others accept
	EnvCreate      Action = "env.create"      // create an environment
	EnvRename      Action = "env.rename"      // rename an environment
	EnvDelete      Action = "env.delete"      // delete an environment, keeping its history
	EnvPurge       Action = "env.purge"       // delete an environment and its history
	EnvConfigure   Action = "env.configure"   // change an environment's labels
	HistoryCompact Action = "history.compact" // remove old revisions of an environment
	MemberApprove  Action = "member.approve"  // add a device that asked to join
	MemberRemove   Action = "member.remove"   // remove a device
	MemberRename   Action = "member.rename"   // change a device's name
	RoleAssign     Action = "role.assign"     // give a device a role
	RoleUnassign   Action = "role.unassign"   // take a role from a device
	PolicyChange   Action = "policy.change"   // replace the policy
	StorageMigrate Action = "storage.migrate" // move the workspace to other storage
)

// Actions lists every action, sorted.
func Actions() []Action {
	out := make([]Action, 0, len(actionKinds))
	for a := range actionKinds {
		out = append(out, a)
	}
	slices.Sort(out)
	return out
}

// targetKind says which fields of a Target an action uses.
type targetKind int

const (
	targetWorkspace targetKind = iota // no fields
	targetEnv                         // Env
	targetDevice                      // Device
	targetRole                        // Role, and Env for a role scoped to an environment
)

var actionKinds = map[Action]targetKind{
	EnvRead:        targetEnv,
	EnvWrite:       targetEnv,
	EnvCreate:      targetWorkspace,
	EnvRename:      targetEnv,
	EnvDelete:      targetEnv,
	EnvPurge:       targetEnv,
	EnvConfigure:   targetEnv,
	HistoryCompact: targetEnv,
	MemberApprove:  targetWorkspace,
	MemberRemove:   targetDevice,
	MemberRename:   targetDevice,
	RoleAssign:     targetRole,
	RoleUnassign:   targetRole,
	PolicyChange:   targetWorkspace,
	StorageMigrate: targetWorkspace,
}

// Target is what an action applies to. Which fields it sets depends on the
// action: an environment id, a device id, or a role (with the environment of
// a role scoped to one).
type Target struct {
	Env    string `json:"env,omitempty"`
	Device string `json:"device,omitempty"`
	Role   string `json:"role,omitempty"`
}

// UnlistedEnv is the id of the environment every evaluation adds to the
// roster: it stands for each environment the roster does not list yet, which
// a policy sees unlabeled and with no roles on it. One evaluation therefore
// answers for every environment, listed or not, so a device walking the
// Control history evaluates each Control once instead of once per
// environment. No roster may list it.
const UnlistedEnv = "*"

// Roster is what a policy sees: the workspace's devices, the roles given to
// them, and its environments. It never holds an environment's name, which
// stays inside the encrypted data.
type Roster struct {
	Devices  []Device  `json:"devices"`
	Bindings []Binding `json:"bindings"`
	Envs     []Env     `json:"envs"`
}

type Device struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// Binding gives a device a role, for the whole workspace or, with Env, for
// one environment.
type Binding struct {
	Device string `json:"device"`
	Role   string `json:"role"`
	Env    string `json:"env,omitempty"`
}

// Env is an environment as the policy sees it: its random id and the labels
// an admin gave it. Labels are visible to anyone who can read storage.
type Env struct {
	ID     string   `json:"id"`
	Labels []string `json:"labels"`
}

func (r Roster) validate() error {
	seen := map[string]bool{}
	for _, d := range r.Devices {
		if d.ID == "" || seen[d.ID] {
			return fmt.Errorf("roster device %q is empty or listed twice", d.ID)
		}
		seen[d.ID] = true
	}
	envs := map[string]bool{}
	for _, e := range r.Envs {
		if e.ID == "" || e.ID == UnlistedEnv || envs[e.ID] {
			return fmt.Errorf("roster environment %q is empty, reserved or listed twice", e.ID)
		}
		envs[e.ID] = true
	}
	for _, b := range r.Bindings {
		if !seen[b.Device] {
			return fmt.Errorf("roster binds role %q to unknown device %q", b.Role, b.Device)
		}
		if !ValidRoleName(b.Role) {
			return fmt.Errorf("roster binds invalid role name %q", b.Role)
		}
		if b.Env != "" && !envs[b.Env] {
			return fmt.Errorf("roster binds role %q for unknown environment %q", b.Role, b.Env)
		}
	}
	return nil
}

// Scope says whether a role is given for the whole workspace or for one
// environment.
type Scope string

const (
	ScopeWorkspace Scope = "workspace"
	ScopeEnv       Scope = "env"
)

// Role is a role a policy declares, with what a screen shows for it.
type Role struct {
	Name        string            `json:"-"`
	Scope       Scope             `json:"scope"`
	Title       map[string]string `json:"title"`       // by language: en, ja
	Description map[string]string `json:"description"` // by language: en, ja
}

func (r Role) validate() error {
	if !ValidRoleName(r.Name) {
		return fmt.Errorf("%w: invalid role name %q", ErrInvalidDecision, r.Name)
	}
	if r.Scope != ScopeWorkspace && r.Scope != ScopeEnv {
		return fmt.Errorf("%w: role %q has scope %q, not workspace or env", ErrInvalidDecision, r.Name, r.Scope)
	}
	if r.Title["en"] == "" {
		return fmt.Errorf("%w: role %q has no English title", ErrInvalidDecision, r.Name)
	}
	return nil
}

// Grant allows Device to take Action on Target.
type Grant struct {
	Device string `json:"device"`
	Action Action `json:"action"`
	Target Target `json:"target"`
}

func (g Grant) validate(roster rosterIndex, d *Decision) error {
	if !roster.devices[g.Device] {
		return fmt.Errorf("%w: a grant names device %q, which is not in the roster", ErrInvalidDecision, g.Device)
	}
	if err := (Request{Action: g.Action, Target: g.Target}).validate(); err != nil {
		return fmt.Errorf("%w: %w", ErrInvalidDecision, err)
	}
	t := g.Target
	switch actionKinds[g.Action] {
	case targetEnv:
		if !roster.envs[t.Env] {
			return fmt.Errorf("%w: %s names environment %q, which is not in the roster", ErrInvalidDecision, g.Action, t.Env)
		}
	case targetDevice:
		if !roster.devices[t.Device] {
			return fmt.Errorf("%w: %s names device %q, which is not in the roster", ErrInvalidDecision, g.Action, t.Device)
		}
	case targetRole:
		role, ok := d.Role(t.Role)
		if !ok {
			return fmt.Errorf("%w: %s names role %q, which the policy does not declare", ErrInvalidDecision, g.Action, t.Role)
		}
		if (role.Scope == ScopeEnv) != (t.Env != "") {
			return fmt.Errorf("%w: %s of %s role %q names environment %q", ErrInvalidDecision, g.Action, role.Scope, t.Role, t.Env)
		}
		if t.Env != "" && !roster.envs[t.Env] {
			return fmt.Errorf("%w: %s names environment %q, which is not in the roster", ErrInvalidDecision, g.Action, t.Env)
		}
	case targetWorkspace:
		// The workspace is always in the roster.
	}
	return nil
}

// Request is one action a change needs.
type Request struct {
	Action Action `json:"action"`
	Target Target `json:"target"`
}

func (r Request) validate() error {
	kind, ok := actionKinds[r.Action]
	if !ok {
		return fmt.Errorf("unknown action %q", r.Action)
	}
	t := r.Target
	var ok2 bool
	switch kind {
	case targetWorkspace:
		ok2 = t == Target{}
	case targetEnv:
		ok2 = t.Env != "" && t.Device == "" && t.Role == ""
	case targetDevice:
		ok2 = t.Device != "" && t.Env == "" && t.Role == ""
	case targetRole:
		ok2 = t.Role != "" && t.Device == ""
	}
	if !ok2 {
		return fmt.Errorf("%s does not take target %+v", r.Action, t)
	}
	return nil
}

// Change is a proposed change to the roster or the policy: the actions it
// needs and the devices that signed it.
type Change struct {
	Required []Request `json:"required"`
	Signers  []string  `json:"signers"`
}

func (c Change) validate() error {
	if len(c.Required) == 0 {
		return errors.New("a change needs at least one action")
	}
	for _, r := range c.Required {
		if err := r.validate(); err != nil {
			return err
		}
	}
	if len(c.Signers) == 0 {
		return errors.New("a change needs at least one signer")
	}
	return nil
}

// Decision is what a policy allows for one roster.
type Decision struct {
	Grants []Grant // sorted, unique; none on UnlistedEnv
	Roles  []Role  // sorted by name
	// unlisted are the grants on UnlistedEnv, sorted, which answer for
	// every environment the roster does not list.
	unlisted []Grant
	listed   map[string]bool
}

// grantsFor returns the grants that answer for target, and target as they
// name it: an environment the roster does not list is UnlistedEnv.
func (d *Decision) grantsFor(target Target) ([]Grant, Target) {
	if target.Env != "" && !d.listed[target.Env] {
		target.Env = UnlistedEnv
		return d.unlisted, target
	}
	return d.Grants, target
}

// Role returns the role the policy declares under name.
func (d *Decision) Role(name string) (Role, bool) {
	for _, r := range d.Roles {
		if r.Name == name {
			return r, true
		}
	}
	return Role{}, false
}

// Allowed reports whether device may take action on target. An environment
// the roster does not list is answered as UnlistedEnv.
func (d *Decision) Allowed(device string, action Action, target Target) bool {
	grants, target := d.grantsFor(target)
	g := Grant{Device: device, Action: action, Target: target}
	_, found := slices.BinarySearchFunc(grants, g, compareGrants)
	return found
}

// HasHolder reports whether any device may take action on target, without
// building the list of all holders. Unlisted environments are handled in
// exactly the same way as Holders.
func (d *Decision) HasHolder(action Action, target Target) bool {
	grants, target := d.grantsFor(target)
	for _, g := range grants {
		if g.Action == action && g.Target == target {
			return true
		}
	}
	return false
}

// Holders lists the devices allowed to take action on target, sorted.
func (d *Decision) Holders(action Action, target Target) []string {
	grants, target := d.grantsFor(target)
	var out []string
	for _, g := range grants {
		if g.Action == action && g.Target == target {
			out = append(out, g.Device)
		}
	}
	return out
}

// HolderChanges reports whether devices are removed or added between two
// decisions for the same action and target. Grants are sorted by device,
// so scanning each filtered list in order avoids allocating holder lists.
func (d *Decision) HolderChanges(next *Decision, action Action, target Target) (removed, added bool) {
	oldGrants, oldTarget := d.grantsFor(target)
	newGrants, newTarget := next.grantsFor(target)
	for {
		for len(oldGrants) > 0 && (oldGrants[0].Action != action || oldGrants[0].Target != oldTarget) {
			oldGrants = oldGrants[1:]
		}
		for len(newGrants) > 0 && (newGrants[0].Action != action || newGrants[0].Target != newTarget) {
			newGrants = newGrants[1:]
		}
		if len(oldGrants) == 0 || len(newGrants) == 0 {
			return removed || len(oldGrants) > 0, added || len(newGrants) > 0
		}
		switch {
		case oldGrants[0].Device < newGrants[0].Device:
			removed = true
			oldGrants = oldGrants[1:]
		case oldGrants[0].Device > newGrants[0].Device:
			added = true
			newGrants = newGrants[1:]
		default:
			oldGrants = oldGrants[1:]
			newGrants = newGrants[1:]
		}
		if removed && added {
			return true, true
		}
	}
}

// Readers lists the devices that may read env, sorted.
func (d *Decision) Readers(env string) []string {
	return d.Holders(EnvRead, Target{Env: env})
}
