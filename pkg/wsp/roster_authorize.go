package wsp

import (
	"bytes"
	"context"
	"slices"

	"github.com/enbu-net/enbu/pkg/policy"
	"github.com/enbu-net/enbu/pkg/signing"
)

// requiredActions lists what the change from parent to child needs, in a
// stable order. Bindings dropped with their device or environment need only
// the removal.
func requiredActions(parent, child *Control) []policy.Request {
	r := requests{seen: map[policy.Request]bool{}}
	r.principals(parent, child)
	r.envs(parent, child)
	r.bindings(parent, child)
	// Naming a successor hands the workspace to a genesis its author signed,
	// as a policy change could.
	if !bytes.Equal(parent.Policy, child.Policy) || !sameSuccessor(parent.Successor, child.Successor) {
		r.add(policy.PolicyChange, policy.Target{})
	}
	if parent.Storage != child.Storage {
		r.add(policy.StorageMigrate, policy.Target{})
	}
	r.compactions(parent, child)
	return r.out
}

// requests collects the requests a change needs, each once, in the order
// they are first named.
type requests struct {
	out  []policy.Request
	seen map[policy.Request]bool
}

func (r *requests) add(a policy.Action, t policy.Target) {
	req := policy.Request{Action: a, Target: t}
	if !r.seen[req] {
		r.seen[req] = true
		r.out = append(r.out, req)
	}
}

func (r *requests) principals(parent, child *Control) {
	for _, p := range child.Principals {
		was, ok := parent.Principal(p.ID)
		switch {
		case !ok || was.Recipient != p.Recipient:
			r.add(policy.MemberApprove, policy.Target{})
		case was.Name != p.Name:
			r.add(policy.MemberRename, policy.Target{Device: string(p.ID)})
		}
	}
	for _, p := range parent.Principals {
		if _, ok := child.Principal(p.ID); !ok {
			r.add(policy.MemberRemove, policy.Target{Device: string(p.ID)})
		}
	}
}

func (r *requests) envs(parent, child *Control) {
	for _, e := range child.Envs {
		was, ok := parent.Env(e.Resource)
		switch {
		case !ok:
			r.add(policy.EnvCreate, policy.Target{})
			if len(e.Labels) > 0 {
				r.add(policy.EnvConfigure, policy.Target{Env: e.Resource})
			}
		case !slices.Equal(was.Labels, e.Labels):
			r.add(policy.EnvConfigure, policy.Target{Env: e.Resource})
		}
	}
	for _, e := range parent.Envs {
		if _, ok := child.Env(e.Resource); !ok {
			r.add(policy.EnvPurge, policy.Target{Env: e.Resource})
		}
	}
}

// bindings compares the role bindings as sets: a team of a thousand members
// lists thousands, and a lookup per binding in the other list is quadratic.
func (r *requests) bindings(parent, child *Control) {
	before, after := bindingSet(parent.Bindings), bindingSet(child.Bindings)
	for _, b := range child.Bindings {
		if !before[b] {
			r.add(policy.RoleAssign, policy.Target{Role: b.Role, Env: b.Env})
		}
	}
	for _, b := range parent.Bindings {
		if after[b] {
			continue
		}
		_, kept := child.Principal(b.Device)
		if _, envKept := child.Env(b.Env); kept && (b.Env == "" || envKept) {
			r.add(policy.RoleUnassign, policy.Target{Role: b.Role, Env: b.Env})
		}
	}
}

func bindingSet(bindings []Binding) map[Binding]bool {
	set := make(map[Binding]bool, len(bindings))
	for _, b := range bindings {
		set[b] = true
	}
	return set
}

// compactions asks to compact each environment, in resource order, whose
// compaction records the change sets differently.
func (r *requests) compactions(parent, child *Control) {
	resources := map[string]bool{}
	for _, sets := range [][]CompactionSet{parent.Compactions, child.Compactions} {
		for _, set := range sets {
			resources[set.Resource] = true
		}
	}
	var changed []string
	for res := range resources {
		if _, ok := child.Env(res); ok && !slices.Equal(parent.CompactionRecords(res), child.CompactionRecords(res)) {
			changed = append(changed, res)
		}
	}
	slices.Sort(changed)
	for _, res := range changed {
		r.compact(res)
	}
}

// authorizationRoster is the roster a change is judged by: the parent's, plus
// the environments the change creates and the roles it gives on them. A new
// environment holds nothing yet, so its creator may set it up in the change
// that creates it.
func authorizationRoster(parent, child *Control) policy.Roster {
	r := *parent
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
func authorizeChild(parent, child *Control) error {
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
		return policyError("parent policy", err)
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
	if err := policy.CheckWidening(was, now, []string{string(child.Author)}); err != nil {
		return invalid("%v", err)
	}
	return nil
}

// decideControl evaluates c and requires that someone may still change its
// policy, so no Control locks the workspace for good.
func decideControl(c *Control) (*policy.Decision, error) {
	d, err := c.Decision()
	if err != nil {
		return nil, err
	}
	if len(d.Holders(policy.PolicyChange, policy.Target{})) == 0 {
		return nil, invalid("nobody could change the policy of this control")
	}
	return d, nil
}

// compact lists the actions a change to a resource's compaction records requires.
func (r *requests) compact(resource string) {
	target := policy.Target{Env: resource}
	r.add(policy.HistoryCompact, target)
	r.add(policy.EnvWrite, target)
}

// AllowsCompaction checks the whole proposed policy change before a purge
// writes its tombstone, including registration of a previously unlisted scope.
func (c *Control) AllowsCompaction(device signing.DeviceID, resource string) (bool, error) {
	child := c.WithEnv(resource)
	r := requests{seen: map[policy.Request]bool{}}
	r.envs(c, &child)
	r.compact(resource)
	p, err := compilePolicy(c.Policy)
	if err != nil {
		return false, err
	}
	return p.AllowChange(context.Background(), authorizationRoster(c, &child), policy.Change{Required: r.out, Signers: []string{string(device)}})
}
