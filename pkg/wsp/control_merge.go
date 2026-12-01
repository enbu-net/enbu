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
	var out Control
	ids := map[signing.DeviceID]bool{}
	for _, c := range append([]Control{base}, heads...) {
		for _, p := range c.Principals {
			ids[p.ID] = true
		}
	}
	for id := range ids {
		if p, ok := mergePrincipal(id, base, heads); ok {
			out.Principals = append(out.Principals, p)
		}
	}
	resources := map[string]bool{}
	for _, c := range append([]Control{base}, heads...) {
		for _, e := range c.Envs {
			resources[e.Resource] = true
		}
	}
	for r := range resources {
		if e, ok := mergeEnv(r, base, heads); ok {
			out.Envs = append(out.Envs, e)
		}
	}
	seen := map[Binding]bool{}
	for _, c := range append([]Control{base}, heads...) {
		for _, b := range c.Bindings {
			if seen[b] {
				continue
			}
			seen[b] = true
			has := func(h Control) bool { return slices.Contains(h.Bindings, b) }
			kept := slices.ContainsFunc(heads, has) // an addition counts
			if slices.Contains(base.Bindings, b) {
				kept = !slices.ContainsFunc(heads, func(h Control) bool { return !has(h) }) // a removal wins
			}
			if kept {
				out.Bindings = append(out.Bindings, b)
			}
		}
	}
	out.Policy = base.Policy
	var changed [][]byte
	for _, h := range heads {
		if !bytes.Equal(h.Policy, base.Policy) && !slices.ContainsFunc(changed, func(p []byte) bool { return bytes.Equal(p, h.Policy) }) {
			changed = append(changed, h.Policy)
		}
	}
	if len(changed) == 1 {
		out.Policy = changed[0]
	}
	// The storage moves like the policy: only when the branches that moved
	// it agree where to.
	out.Storage = base.Storage
	var moved []string
	for _, h := range heads {
		if h.Storage != base.Storage && !slices.Contains(moved, h.Storage) {
			moved = append(moved, h.Storage)
		}
	}
	if len(moved) == 1 {
		out.Storage = moved[0]
	}
	out.Compactions = mergeCompactions(base, heads, true)
	return tidy(out)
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
	out.Storage = base.Storage
	if !slices.ContainsFunc(heads[1:], func(h Control) bool { return h.Storage != heads[0].Storage }) {
		out.Storage = heads[0].Storage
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
		bytes.Equal(a.Policy, b.Policy) && a.Storage == b.Storage &&
		slices.EqualFunc(a.Compactions, b.Compactions, func(x, y CompactionSet) bool {
			return x.Resource == y.Resource && slices.Equal(x.Records, y.Records)
		})
}

// mergeBranches finds the base of heads and what each branch counts as: its
// head, or the base when the branch is discarded. standing is how many count.
func mergeBranches(heads []*Verified, get func(digest.Digest) (*Verified, bool)) (*Verified, []Control, int, error) {
	if len(heads) < 2 {
		return nil, nil, 0, invalid("a merge needs at least two heads")
	}
	ancestors := make([]map[digest.Digest]*Verified, len(heads))
	for i, h := range heads {
		a, err := controlAncestors(h, get)
		if err != nil {
			return nil, nil, 0, err
		}
		ancestors[i] = a
	}
	base := mergeBase(ancestors)
	if base == nil {
		return nil, nil, 0, invalid("the competing controls share no ancestor")
	}
	baseAncestors, err := controlAncestors(base, get)
	if err != nil {
		return nil, nil, 0, err
	}
	effective := make([]Control, len(heads))
	standing := 0
	for i, h := range heads {
		effective[i] = h.Control
		if branchStands(i, heads, ancestors[i], baseAncestors, base) {
			standing++
		} else {
			effective[i] = base.Control
		}
	}
	return base, effective, standing, nil
}

// branchStands reports whether the branch of head i counts. A Control on it
// whose author another head removed, or stripped of a role the author had in
// the base, is void, and so is the whole branch, since later Controls on it
// build on that one.
func branchStands(i int, heads []*Verified, ancestors, baseAncestors map[digest.Digest]*Verified, base *Verified) bool {
	for d, c := range ancestors {
		if baseAncestors[d] != nil {
			continue
		}
		if _, ok := base.Principal(c.Author); !ok {
			continue
		}
		for j, other := range heads {
			if j == i {
				continue
			}
			if _, ok := other.Principal(c.Author); !ok {
				return false
			}
			for _, b := range base.Bindings {
				if b.Device == c.Author && !slices.Contains(other.Bindings, b) {
					return false
				}
			}
		}
	}
	return true
}

func mergePrincipal(id signing.DeviceID, base Control, heads []Control) (Principal, bool) {
	b, inBase := base.Principal(id)
	var listed []Principal
	for _, h := range heads {
		if p, ok := h.Principal(id); ok {
			listed = append(listed, p)
		} else if inBase {
			return Principal{}, false // removed on a branch
		}
	}
	recipient := ""
	if inBase {
		recipient = b.Recipient
	}
	changed := ""
	for _, p := range listed {
		if p.Recipient == recipient {
			continue
		}
		if changed != "" && changed != p.Recipient {
			return Principal{}, false // changed differently on two branches
		}
		changed = p.Recipient
	}
	if changed != "" {
		recipient = changed
	}
	out := listed[0]
	out.Recipient = recipient
	// No operation renames a principal, so branches agree on its name; should
	// they not, every verifier still picks the same one.
	for _, p := range listed[1:] {
		if p.Name < out.Name {
			out.Name = p.Name
		}
	}
	if inBase {
		out.Name = b.Name
	}
	return out, true
}

// mergeBase is the highest common ancestor of every head, the smallest digest
// among equal heights. A Control is higher than each of its parents, so it is
// never an ancestor of another common ancestor.
func mergeBase(ancestors []map[digest.Digest]*Verified) *Verified {
	var base *Verified
	for d, c := range ancestors[0] {
		common := true
		for _, a := range ancestors[1:] {
			if a[d] == nil {
				common = false
				break
			}
		}
		if !common {
			continue
		}
		if base == nil || c.Height > base.Height || (c.Height == base.Height && d < base.Digest) {
			base = c
		}
	}
	return base
}

func controlAncestors(head *Verified, get func(digest.Digest) (*Verified, bool)) (map[digest.Digest]*Verified, error) {
	out := map[digest.Digest]*Verified{}
	queue := []*Verified{head}
	for len(queue) > 0 {
		c := queue[0]
		queue = queue[1:]
		if out[c.Digest] != nil {
			continue
		}
		out[c.Digest] = c
		for _, p := range c.Parents {
			parent, ok := get(p)
			if !ok {
				return nil, invalid("control %s names a parent %s that is not verified", c.Digest, p)
			}
			queue = append(queue, parent)
		}
	}
	return out, nil
}

// samePrincipals reports whether a and b, both sorted by ID, list the same
// principals with the same keys and names.
func samePrincipals(a, b []Principal) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i].ID != b[i].ID || a[i].Signing.DeviceID() != b[i].Signing.DeviceID() || a[i].Recipient != b[i].Recipient || a[i].Name != b[i].Name {
			return false
		}
	}
	return true
}
