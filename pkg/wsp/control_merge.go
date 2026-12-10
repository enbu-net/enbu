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
//     as the base. Signatures cannot tell a concurrent change from one a
//     device forked from an older Control after it lost its role, so both
//     are discarded alike; MergeKeeping lets the resolver keep the branch its
//     device accepted first.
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
// When the merge above breaks that, the join keeps only what every standing
// head and the base keep, so a discarded branch still removes nobody. When
// every branch is discarded (as when two devices removed each other), it
// keeps what every head keeps. When that does not decide, the merge fails.
func Merge(heads []*Verified, get func(digest.Digest) (*Verified, bool)) (Control, error) {
	return MergeKeeping(heads, get, nil)
}

// union merges the standing branches: removals win, additions count.
// superseded lists the successors a standing branch passed over.
func union(base *Control, heads []Control, superseded map[digest.Digest]bool) Control {
	all := append([]Control{*base}, heads...)
	out := Control{
		Principals: unionPrincipals(all, base, heads),
		Envs:       unionEnvs(all, base, heads),
		Bindings:   unionBindings(all, heads),
		// The policy moves only when the branches that changed it agree on
		// where to. The storage moves wherever a branch moved it: an admin
		// whose move saw no other already saved it to enbu.toml, and no
		// device can tell which one, so a merge staying behind would strand
		// that admin.
		Policy:      agreedChange(base, heads, policyOf, bytes.Equal),
		Storage:     movedStorage(base, heads),
		Successor:   namedSuccessor(heads, superseded),
		Compactions: mergeCompactions(base, heads, true),
	}
	return tidy(&out)
}

func unionPrincipals(all []Control, base *Control, heads []Control) []Principal {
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

func unionEnvs(all []Control, base *Control, heads []Control) []Env {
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

// intersection keeps what every head keeps: principals with the same
// recipient, bindings, environments with the labels every head gives them,
// the policy when every head has the same one (else the base's), and the
// compaction records every head lists.
func intersection(base *Control, heads []Control) Control {
	var out Control
	for _, p := range heads[0].Principals {
		kept := true
		for i := range heads[1:] {
			h := &heads[i+1]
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
		for i := range heads[1:] {
			h := &heads[i+1]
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
	out.Policy = commonValue(base, heads, policyOf, bytes.Equal)
	out.Storage = commonValue(base, heads, storageOf, sameString)
	out.Successor = commonValue(base, heads, successorOf, sameSuccessor)
	out.Compactions = mergeCompactions(base, heads, false)
	return tidy(&out)
}

// tidy drops what lost its principal or environment and sorts the rest.
func tidy(c *Control) Control {
	t := c.canonical()
	t.Bindings = slices.DeleteFunc(t.Bindings, func(b Binding) bool {
		_, member := t.Principal(b.Device)
		_, env := t.Env(b.Env)
		return !member || (b.Env != "" && !env)
	})
	t.Compactions = slices.DeleteFunc(t.Compactions, func(set CompactionSet) bool {
		_, ok := t.Env(set.Resource)
		return !ok
	})
	if len(t.Bindings) == 0 {
		t.Bindings = nil
	}
	if len(t.Compactions) == 0 {
		t.Compactions = nil
	}
	return t
}

// checkJoin requires merged to decide and to let nobody read an environment,
// listed or not, that no head lets them read.
func checkJoin(heads []Control, merged *Control) error {
	if len(merged.Principals) == 0 {
		return invalid("the merged control has no principal")
	}
	now, err := decideControl(merged)
	if err != nil {
		return err
	}
	decisions := make([]*policy.Decision, len(heads))
	for i := range heads {
		if decisions[i], err = heads[i].Decision(); err != nil {
			return err
		}
	}
	if device, env, ok := now.NewReader(decisions); ok {
		return invalid("the merged control lets %s read %s, which no head allows", device, env)
	}
	return nil
}

func mergeEnv(resource string, base *Control, heads []Control) (Env, bool) {
	b, inBase := base.Env(resource)
	var listed []Env
	for i := range heads {
		h := &heads[i]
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
func mergeCompactions(base *Control, heads []Control, additions bool) []CompactionSet {
	resources := map[string]bool{}
	collect := func(c *Control) {
		for _, set := range c.Compactions {
			resources[set.Resource] = true
		}
	}
	collect(base)
	for i := range heads {
		collect(&heads[i])
	}
	var merged Control
	for resource := range resources {
		inBase := map[digest.Digest]bool{}
		for _, d := range base.CompactionRecords(resource) {
			inBase[d] = true
		}
		listed := map[digest.Digest]int{}
		for i := range heads {
			c := &heads[i]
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
func sameContent(a, b *Control) bool {
	ac, bc := a.canonical(), b.canonical()
	return samePrincipals(ac.Principals, bc.Principals) &&
		slices.Equal(ac.Bindings, bc.Bindings) &&
		slices.EqualFunc(ac.Envs, bc.Envs, sameEnv) &&
		bytes.Equal(ac.Policy, bc.Policy) && ac.Storage == bc.Storage && sameSuccessor(ac.Successor, bc.Successor) &&
		slices.EqualFunc(ac.Compactions, bc.Compactions, func(x, y CompactionSet) bool {
			return x.Resource == y.Resource && slices.Equal(x.Records, y.Records)
		})
}
