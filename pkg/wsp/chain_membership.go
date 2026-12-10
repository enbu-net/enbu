package wsp

import (
	"github.com/enbu-net/enbu/pkg/signing"
	"github.com/opencontainers/go-digest"
)

// SameMembersSince reports whether the view has one head and every Control
// `from` (excluded) to that head lists the members from lists: they changed
// only the compactions. A removal undone by a later approval does not count as
// unchanged.
func (v *ControlView) SameMembersSince(from digest.Digest) bool {
	start, ok := v.Get(from)
	if !ok || v.Forked() {
		return false
	}
	seen := map[digest.Digest]bool{from: true}
	queue := []*Verified{v.Heads[0]}
	for len(queue) > 0 {
		c := queue[0]
		queue = queue[1:]
		if seen[c.Digest] {
			continue
		}
		seen[c.Digest] = true
		if !c.SameMembers(&start.Control) || len(c.Parents) == 0 {
			return false
		}
		for _, p := range c.Parents {
			parent, ok := v.Get(p)
			if !ok {
				return false
			}
			queue = append(queue, parent)
		}
	}
	return true
}

// Since returns from and every Control of head's history that from does not
// precede: the Controls in force at some point after from, up to head. A
// Control on a fork branch from never saw counts too, unless the resolution
// discarded that branch (countedParents). It returns nil when the
// view lacks from, head or a Control between them, or when head does not
// descend from from: a Control on another branch says nothing about what
// held since from.
func (v *ControlView) Since(from, head digest.Digest) []*Verified {
	start, ok := v.Get(from)
	if !ok {
		return nil
	}
	older := map[digest.Digest]bool{}
	queue := []digest.Digest{from}
	for len(queue) > 0 {
		d := queue[0]
		queue = queue[1:]
		if older[d] {
			continue
		}
		c, ok := v.Get(d)
		if !ok {
			return nil
		}
		older[d] = true
		queue = append(queue, c.Parents...)
	}
	out := []*Verified{start}
	seen := map[digest.Digest]bool{}
	reached := false
	queue = []digest.Digest{head}
	for len(queue) > 0 {
		d := queue[0]
		queue = queue[1:]
		reached = reached || d == from
		if seen[d] || older[d] {
			continue
		}
		seen[d] = true
		c, ok := v.Get(d)
		if !ok {
			return nil
		}
		out = append(out, c)
		queue = append(queue, v.countedParents(c)...)
	}
	// A head on another branch has no history since from. A discarded
	// branch does not lead back to from either, though head follows it.
	if !reached {
		if all, ok := v.ancestors(head); !ok || !all[from] {
			return nil
		}
	}
	return out
}

// MembershipUnbroken checks that id was never removed between from and head.
// Absence before a device first joins is not removal. This also lets a device
// judge whether its own accepted-state checkpoint predates a revocation.
// Fork branches are checked until they meet the ancestors of from, except
// the branches a resolution discarded (countedParents): a removal on one
// breaks nobody's membership, and a Control of one still dates what a member
// signed while it was the head that member knew.
type membershipQuery struct {
	head, from digest.Digest
	id         signing.DeviceID
}

func (v *ControlView) MembershipUnbroken(head, from digest.Digest, id signing.DeviceID) bool {
	key := membershipQuery{head: head, from: from, id: id}
	if cached, ok := v.membership.Load(key); ok {
		if unbroken, ok := cached.(bool); ok {
			return unbroken
		}
	}
	result := v.membershipUnbroken(head, from, id)
	v.membership.Store(key, result)
	return result
}

// Signed states commonly share a Control epoch. Memoizing its decision avoids
// re-walking the same immutable history for every candidate revision.
func (v *ControlView) membershipUnbroken(head, from digest.Digest, id signing.DeviceID) bool {
	older, ok := v.ancestors(from)
	if !ok {
		return false
	}
	seen := map[digest.Digest]bool{}
	reached := false
	queue := []digest.Digest{head}
	for len(queue) > 0 {
		d := queue[0]
		queue = queue[1:]
		if d == from {
			reached = true
		}
		if seen[d] || older[d] {
			continue
		}
		seen[d] = true
		c, ok := v.Get(d)
		if !ok || v.removes(c, id) {
			return false
		}
		queue = append(queue, v.countedParents(c)...)
	}
	if reached {
		return true
	}
	// from is on a branch a resolution discarded. The branch changed
	// nothing, but what a device signed while it held is still the device's:
	// id was not removed in any Control that counts, so it stayed a member.
	all, ok := v.ancestors(head)
	return ok && all[from]
}

// ancestors returns from and every Control before it; false when one is
// missing from the view.
func (v *ControlView) ancestors(from digest.Digest) (map[digest.Digest]bool, bool) {
	older := map[digest.Digest]bool{}
	queue := []digest.Digest{from}
	for len(queue) > 0 {
		d := queue[0]
		queue = queue[1:]
		if older[d] {
			continue
		}
		c, ok := v.Get(d)
		if !ok {
			return nil, false
		}
		older[d] = true
		queue = append(queue, c.Parents...)
	}
	return older, true
}

// removes reports whether c drops id that a parent listed, or a parent is
// missing from the view.
func (v *ControlView) removes(c *Verified, id signing.DeviceID) bool {
	if _, present := c.Principal(id); present {
		return false
	}
	for _, p := range c.Parents {
		parent, ok := v.Get(p)
		if !ok {
			return true
		}
		if _, wasPresent := parent.Principal(id); wasPresent {
			return true
		}
	}
	return false
}
