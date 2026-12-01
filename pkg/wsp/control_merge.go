package wsp

import (
	"bytes"
	"slices"

	"github.com/enbu-net/enbu/pkg/policy"
	"github.com/enbu-net/enbu/pkg/signing"
	"github.com/opencontainers/go-digest"
)

// Merge computes the Control that joins heads, a 3-way merge of each head
// against their common ancestor (the base). get looks up any verified
// ancestor of the heads. The result holds the principals, role bindings,
// environments, policy and compactions; the caller fills in the rest.
//
// The merge is deterministic, so a resolution is valid only when it lists
// exactly this:
//
//   - A branch is the Controls an ancestor of its head but not of the base. A
//     branch holding a Control whose author another head removed, or whose
//     role in the base another head took away, is discarded: its head counts
//     as the base. A device that lost its roles on one branch cannot change
//     anything through a concurrent branch, even one forked from an older
//     Control.
//   - Principals: one of the base stays only if every head still lists it; a
//     removal on any branch wins. One that is not in the base is added if any
//     head added it. One whose recipient two branches changed differently, or
//     that two branches added with different recipients, is left out; it is
//     approved again.
//   - Role bindings and environments, and each environment's labels, follow
//     the same rule: what the base has stays only if every head keeps it, and
//     what a head added is added. A binding stays only with its device and
//     environment.
//   - The policy is the base's, unless the heads that changed it all changed
//     it to the same module.
//   - Compactions: see mergeCompactions.
//
// The joined Control must still decide: its policy evaluates, someone may
// change the policy, and every device that reads an environment the base had
// reads it in some head, so no join lets anyone read what no branch allowed.
// When the merge above breaks that, or every branch is discarded (as when
// two devices removed each other), the join keeps only what every head
// keeps. When even that does not decide, the merge fails.
func Merge(heads []*Verified, get func(digest.Digest) (*Verified, bool)) (Control, error) {
	base, effective, standing, err := mergeBranches(heads, get)
	if err != nil {
		return Control{}, err
	}
	if standing > 0 {
		merged := union(base.Control, effective)
		if err := checkJoin(base.Control, effective, merged); err == nil {
			return merged, nil
		}
	}
	all := make([]Control, len(heads))
	for i, h := range heads {
		all[i] = h.Control
	}
	merged := intersection(base.Control, all)
	if err := checkJoin(base.Control, all, merged); err != nil {
		return Control{}, err
	}
	return merged, nil
}

// union merges the standing branches: removals win, additions count.
func union(base Control, heads []Control) Control {
	all := append([]Control{base}, heads...)
	out := Control{
		Principals:  unionPrincipals(all, base, heads),
		Envs:        unionEnvs(all, base, heads),
		Bindings:    unionBindings(all, heads),
		Policy:      unionPolicy(base, heads),
		Compactions: mergeCompactions(base, heads, true),
	}
	return tidy(out)
}

func unionPrincipals(all []Control, base Control, heads []Control) []Principal {
	ids := map[signing.DeviceID]bool{}
	for i := range all {
		for _, p := range all[i].Principals {
			ids[p.ID] = true
		}
	}
	var out []Principal
	for id := range ids {
		if p, ok := mergePrincipal(id, base, heads); ok {
			out = append(out, p)
		}
	}
	return out
}

func unionEnvs(all []Control, base Control, heads []Control) []Env {
	resources := map[string]bool{}
	for i := range all {
		for _, e := range all[i].Envs {
			resources[e.Resource] = true
		}
	}
	var out []Env
	for r := range resources {
		if e, ok := mergeEnv(r, base, heads); ok {
			out = append(out, e)
		}
	}
	return out
}

// unionBindings keeps a binding the base held only while every head still
// holds it (a removal wins), and a new one some head added.
func unionBindings(all []Control, heads []Control) []Binding {
	held := make([]map[Binding]bool, len(all)) // all[0] is the base
	for i := range all {
		held[i] = make(map[Binding]bool, len(all[i].Bindings))
		for _, b := range all[i].Bindings {
			held[i][b] = true
		}
	}
	seen := map[Binding]bool{}
	var out []Binding
	for i := range all {
		for _, b := range all[i].Bindings {
			if seen[b] {
				continue
			}
			seen[b] = true
			inHeads := 0
			for h := 1; h < len(held); h++ {
				if held[h][b] {
					inHeads++
				}
			}
			kept := inHeads > 0
			if held[0][b] {
				kept = inHeads == len(heads)
			}
			if kept {
				out = append(out, b)
			}
		}
	}
	return out
}

// unionPolicy is the one policy the heads changed the base's to, or the
// base's when none or several.
func unionPolicy(base Control, heads []Control) []byte {
	var changed [][]byte
	for i := range heads {
		p := heads[i].Policy
		if !bytes.Equal(p, base.Policy) && !slices.ContainsFunc(changed, func(c []byte) bool { return bytes.Equal(c, p) }) {
			changed = append(changed, p)
		}
	}
	if len(changed) == 1 {
		return changed[0]
	}
	return base.Policy
}

// intersection keeps what every head keeps: principals with the same
// recipient, bindings, environments with the labels every head gives them,
// the policy when every head has the same one (else the base's), and the
// compaction records every head lists.
func intersection(base Control, heads []Control) Control {
	var out Control
	for _, p := range heads[0].Principals {
		kept := true
		for _, h := range heads[1:] {
			q, ok := h.Principal(p.ID)
			kept = kept && ok && q.Recipient == p.Recipient
			if ok && q.Name < p.Name {
				p.Name = q.Name
			}
		}
		if kept {
			out.Principals = append(out.Principals, p)
		}
	}
	for _, e := range heads[0].Envs {
		kept := true
		for _, h := range heads[1:] {
			f, ok := h.Env(e.Resource)
			kept = kept && ok
			e.Labels = slices.DeleteFunc(slices.Clone(e.Labels), func(l string) bool { return !slices.Contains(f.Labels, l) })
		}
		if kept {
			out.Envs = append(out.Envs, e)
		}
	}
	for _, b := range heads[0].Bindings {
		if !slices.ContainsFunc(heads[1:], func(h Control) bool { return !slices.Contains(h.Bindings, b) }) {
			out.Bindings = append(out.Bindings, b)
		}
	}
	out.Policy = base.Policy
	if !slices.ContainsFunc(heads[1:], func(h Control) bool { return !bytes.Equal(h.Policy, heads[0].Policy) }) {
		out.Policy = heads[0].Policy
	}
	out.Compactions = mergeCompactions(base, heads, false)
	return tidy(out)
}

// tidy drops what lost its principal or environment and sorts the rest.
func tidy(c Control) Control {
	c = c.canonical()
	c.Bindings = slices.DeleteFunc(c.Bindings, func(b Binding) bool {
		_, member := c.Principal(b.Device)
		_, env := c.Env(b.Env)
		return !member || (b.Env != "" && !env)
	})
	c.Compactions = slices.DeleteFunc(c.Compactions, func(set CompactionSet) bool {
		_, ok := c.Env(set.Resource)
		return !ok
	})
	if len(c.Bindings) == 0 {
		c.Bindings = nil
	}
	if len(c.Compactions) == 0 {
		c.Compactions = nil
	}
	return c
}

// checkJoin requires merged to decide and to let nobody read an environment
// of the base that no head lets them read.
func checkJoin(base Control, heads []Control, merged Control) error {
	if len(merged.Principals) == 0 {
		return invalid("the merged control has no principal")
	}
	now, err := decideControl(merged)
	if err != nil {
		return err
	}
	decisions := make([]*policy.Decision, len(heads))
	for i, h := range heads {
		if decisions[i], err = h.Decision(); err != nil {
			return err
		}
	}
	for _, g := range now.Grants {
		if g.Action != policy.EnvRead {
			continue
		}
		if _, ok := base.Env(g.Target.Env); !ok {
			continue
		}
		if !slices.ContainsFunc(decisions, func(d *policy.Decision) bool { return d.Allowed(g.Device, policy.EnvRead, g.Target) }) {
			return invalid("the merged control lets %s read %s, which no head allows", g.Device, g.Target.Env)
		}
	}
	return nil
}

func mergeEnv(resource string, base Control, heads []Control) (Env, bool) {
	b, inBase := base.Env(resource)
	var listed []Env
	for _, h := range heads {
		if e, ok := h.Env(resource); ok {
			listed = append(listed, e)
		} else if inBase {
			return Env{}, false // purged on a branch
		}
	}
	out := Env{Resource: resource}
	labels := map[string]bool{}
	for _, e := range listed {
		for _, l := range e.Labels {
			labels[l] = true
		}
	}
	for l := range labels {
		if inBase && slices.Contains(b.Labels, l) && slices.ContainsFunc(listed, func(e Env) bool { return !slices.Contains(e.Labels, l) }) {
			continue // removed on a branch
		}
		out.Labels = append(out.Labels, l)
	}
	return out, true
}

// mergeCompactions merges the compaction records by resource. A record of the
// base stays only if every head still lists it, since a compaction drops only
// records that the ones it adds replace; with additions, a record not in the
// base is added if any head added it. Without, only the records every head
// lists stay.
func mergeCompactions(base Control, heads []Control, additions bool) []CompactionSet {
	resources := map[string]bool{}
	for _, c := range append([]Control{base}, heads...) {
		for _, set := range c.Compactions {
			resources[set.Resource] = true
		}
	}
	var merged Control
	for resource := range resources {
		inBase := map[digest.Digest]bool{}
		for _, d := range base.CompactionRecords(resource) {
			inBase[d] = true
		}
		listed := map[digest.Digest]int{}
		for _, c := range heads {
			for _, d := range c.CompactionRecords(resource) {
				listed[d]++
			}
		}
		var records []digest.Digest
		for d, n := range listed {
			if n == len(heads) || (additions && !inBase[d]) {
				records = append(records, d)
			}
		}
		merged.SetCompactionRecords(resource, records)
	}
	return merged.Compactions
}

// sameContent reports whether a and b list the same principals, bindings,
// environments, policy and compactions.
func sameContent(a, b Control) bool {
	a, b = a.canonical(), b.canonical()
	return samePrincipals(a.Principals, b.Principals) &&
		slices.Equal(a.Bindings, b.Bindings) &&
		slices.EqualFunc(a.Envs, b.Envs, sameEnv) &&
		bytes.Equal(a.Policy, b.Policy) &&
		slices.EqualFunc(a.Compactions, b.Compactions, func(x, y CompactionSet) bool {
			return x.Resource == y.Resource && slices.Equal(x.Records, y.Records)
		})
}
