package wsp

import (
	"bytes"
	"context"
	"slices"

	"github.com/enbu-net/enbu/pkg/policy"
)

// requiredActions lists what the change from parent to child needs, in a
// stable order. Bindings dropped with their device or environment need only
// the removal.
func requiredActions(parent, child Control) []policy.Request {
	var out []policy.Request
	add := func(a policy.Action, t policy.Target) {
		r := policy.Request{Action: a, Target: t}
		if !slices.Contains(out, r) {
			out = append(out, r)
		}
	}
	for _, p := range child.Principals {
		was, ok := parent.Principal(p.ID)
		switch {
		case !ok || was.Recipient != p.Recipient:
			add(policy.MemberApprove, policy.Target{})
		case was.Name != p.Name:
			add(policy.MemberRename, policy.Target{Device: string(p.ID)})
		}
	}
	for _, p := range parent.Principals {
		if _, ok := child.Principal(p.ID); !ok {
			add(policy.MemberRemove, policy.Target{Device: string(p.ID)})
		}
	}
	for _, e := range child.Envs {
		was, ok := parent.Env(e.Resource)
		switch {
		case !ok:
			add(policy.EnvCreate, policy.Target{})
			if len(e.Labels) > 0 {
				add(policy.EnvConfigure, policy.Target{Env: e.Resource})
			}
		case !slices.Equal(was.Labels, e.Labels):
			add(policy.EnvConfigure, policy.Target{Env: e.Resource})
		}
	}
	for _, e := range parent.Envs {
		if _, ok := child.Env(e.Resource); !ok {
			add(policy.EnvPurge, policy.Target{Env: e.Resource})
		}
	}
	for _, b := range child.Bindings {
		if !slices.Contains(parent.Bindings, b) {
			add(policy.RoleAssign, policy.Target{Role: b.Role, Env: b.Env})
		}
	}
	for _, b := range parent.Bindings {
		if slices.Contains(child.Bindings, b) {
			continue
		}
		_, kept := child.Principal(b.Device)
		if _, envKept := child.Env(b.Env); kept && (b.Env == "" || envKept) {
			add(policy.RoleUnassign, policy.Target{Role: b.Role, Env: b.Env})
		}
	}
	if !bytes.Equal(parent.Policy, child.Policy) {
		add(policy.PolicyChange, policy.Target{})
	}
	if parent.Storage != child.Storage {
		add(policy.StorageMigrate, policy.Target{})
	}
	resources := map[string]bool{}
	for _, set := range append(slices.Clone(parent.Compactions), child.Compactions...) {
		resources[set.Resource] = true
	}
	var changed []string
	for r := range resources {
		if _, ok := child.Env(r); ok && !slices.Equal(parent.CompactionRecords(r), child.CompactionRecords(r)) {
			changed = append(changed, r)
		}
	}
	slices.Sort(changed)
	for _, r := range changed {
		add(policy.HistoryCompact, policy.Target{Env: r})
	}
	return out
}

// authorizationRoster is the roster a change is judged by: the parent's, plus
// the environments the change creates and the roles it gives on them. A new
// environment holds nothing yet, so its creator may set it up in the change
// that creates it.
func authorizationRoster(parent, child Control) policy.Roster {
	r := parent
	r.Envs = slices.Clone(parent.Envs)
	r.Bindings = slices.Clone(parent.Bindings)
	for _, e := range child.Envs {
		if _, ok := parent.Env(e.Resource); ok {
			continue
		}
		r.Envs = append(r.Envs, e)
		for _, b := range child.Bindings {
			if b.Env == e.Resource {
				if _, ok := parent.Principal(b.Device); ok {
					r.Bindings = append(r.Bindings, b)
				}
			}
		}
	}
	slices.SortFunc(r.Envs, compareEnvs)
	slices.SortFunc(r.Bindings, compareBindings)
	return r.Roster()
}

// authorizeChild checks that the parent's policy accepts child, signed by
// author, and that child still decides: its policy evaluates, someone may
// change the policy, and nobody reads an environment without a reader's
// signature.
func authorizeChild(parent, child Control) error {
	required := requiredActions(parent, child)
	if len(required) == 0 {
		return invalid("control changes nothing")
	}
	p, err := compilePolicy(parent.Policy)
	if err != nil {
		return err
	}
	// The parent's policy must decide for the roster the change is judged
	// by, which is the parent's own unless the change creates environments;
	// AllowChange evaluates allow_change alone.
	roster := authorizationRoster(parent, child)
	if _, err := evaluate(p, roster); err != nil {
		return err
	}
	ok, err := p.AllowChange(context.Background(), roster, policy.Change{Required: required, Signers: []string{string(child.Author)}})
	if err != nil {
		return invalid("parent policy: %v", err)
	}
	if !ok {
		return invalid("the policy does not let %s make this change", child.Author)
	}
	was, err := parent.Decision()
	if err != nil {
		return err
	}
	now, err := decideControl(child)
	if err != nil {
		return err
	}
	if err := policy.CheckWidening(parent.Roster(), was, now, []string{string(child.Author)}); err != nil {
		return invalid("%v", err)
	}
	return nil
}

// decideControl evaluates c and requires that someone may still change its
// policy, so no Control locks the workspace for good.
func decideControl(c Control) (*policy.Decision, error) {
	d, err := c.Decision()
	if err != nil {
		return nil, err
	}
	if len(d.Holders(policy.PolicyChange, policy.Target{})) == 0 {
		return nil, invalid("nobody could change the policy of this control")
	}
	return d, nil
}
