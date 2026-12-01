package wsp

import (
	"slices"

	"github.com/enbu-net/enbu/pkg/signing"
	"github.com/opencontainers/go-digest"
)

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
