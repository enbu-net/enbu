package wsp

import (
	"slices"

	"github.com/enbu-net/enbu/pkg/signing"
	"github.com/opencontainers/go-digest"
)

// merging is what mergeBranches finds: the base, what each branch counts as
// (its head, or the base when the branch is discarded), which branches count
// (stands), and the successors a standing branch already passed over
// (supersededSuccessors).
type merging struct {
	base       *Verified
	effective  []Control
	stands     []bool
	superseded map[digest.Digest]bool
}

// mergeBranches finds the base of heads and what each branch counts as. The
// branches of keep count although they would be discarded; keep naming any
// other head is an error, so one merge has one encoding.
func mergeBranches(heads []*Verified, get func(digest.Digest) (*Verified, bool), keep []digest.Digest) (merging, error) {
	ancestors, base, baseAncestors, err := branches(heads, get)
	if err != nil {
		return merging{}, err
	}
	m := merging{base: base, effective: make([]Control, len(heads)), stands: make([]bool, len(heads))}
	kept := 0
	for i, h := range heads {
		m.effective[i] = h.Control
		m.stands[i] = branchStands(i, heads, ancestors[i], baseAncestors, base)
		if slices.Contains(keep, h.Digest) {
			if m.stands[i] {
				return merging{}, invalid("kept head %s is not discarded", h.Digest)
			}
			m.stands[i] = true
			kept++
		}
		if !m.stands[i] {
			m.effective[i] = base.Control
		}
	}
	if kept != len(keep) {
		return merging{}, invalid("a kept head is not one of the joined heads")
	}
	m.superseded = supersededSuccessors(heads, ancestors, m.stands)
	return m, nil
}

// supersededSuccessors returns the successor geneses some standing head's
// history named and that head names no more: a join on that branch already
// chose another, so every later join does too (namedSuccessor).
func supersededSuccessors(heads []*Verified, ancestors []map[digest.Digest]*Verified, stands []bool) map[digest.Digest]bool {
	out := map[digest.Digest]bool{}
	for i, h := range heads {
		if !stands[i] {
			continue
		}
		var own digest.Digest
		if h.Successor != nil {
			own = h.Successor.Genesis
		}
		for _, a := range ancestors[i] {
			if a.Successor != nil && a.Successor.Genesis != own {
				out[a.Successor.Genesis] = true
			}
		}
	}
	return out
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

func mergePrincipal(id signing.DeviceID, base *Control, heads []Control) (Principal, bool) {
	b, inBase := base.Principal(id)
	var listed []Principal
	for i := range heads {
		h := &heads[i]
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
	out.Name = mergeName(b.Name, inBase, listed)
	return out, true
}

// mergeName is the name the branches leave a principal: the smallest one a
// branch gave it, so every verifier picks the same, or the base's while no
// branch renamed it.
func mergeName(base string, inBase bool, listed []Principal) string {
	name, renamed := base, false
	for _, p := range listed {
		if inBase && p.Name == base {
			continue
		}
		if !renamed || p.Name < name {
			name, renamed = p.Name, true
		}
	}
	return name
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
