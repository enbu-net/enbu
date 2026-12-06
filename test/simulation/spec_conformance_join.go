package simulation

import (
	"slices"

	"github.com/enbu-net/enbu/pkg/signing"
	"github.com/enbu-net/enbu/pkg/wsp"
	"github.com/opencontainers/go-digest"
)

// specJoin is a join of control.qnt: its parents, their merge base, and the
// parents whose branch stands (branchStands).
type specJoin struct {
	m        *wsp.Control
	parents  []*wsp.Control
	base     *wsp.Control
	standing []*wsp.Control
}

// checkJoin is joinNoWider for every join, and removalWins and
// revokedChangesNothing (while some branch stands) for a join that keeps no
// discarded branch: keeping one lets its changes count (control_choice.qnt).
func (d *specDAG) checkJoin(n *specNode) *specFailure {
	j := d.join(n)
	if f := j.noWider(d.resources); f != nil {
		return f
	}
	if len(n.c.Kept) > 0 {
		return nil
	}
	if f := j.removalWins(); f != nil {
		return f
	}
	if len(j.standing) == 0 {
		return nil
	}
	return j.revokedChangesNothing(d.resources)
}

func (d *specDAG) join(n *specNode) *specJoin {
	j := &specJoin{m: &n.c.Control}
	heads := n.c.Parents
	for _, p := range heads {
		j.parents = append(j.parents, &d.node(p).c.Control)
	}
	base := d.mergeBase(heads)
	j.base = &base.c.Control
	for i := range heads {
		if d.stands(i, heads, base) {
			j.standing = append(j.standing, j.parents[i])
		}
	}
	return j
}

// mergeBase is the highest common ancestor of heads, the smallest digest
// among equals.
func (d *specDAG) mergeBase(heads []digest.Digest) *specNode {
	var base *specNode
	for a := range d.node(heads[0]).anc {
		if slices.ContainsFunc(heads[1:], func(h digest.Digest) bool { return !d.node(h).anc[a] }) {
			continue
		}
		c := d.node(a)
		if base == nil || c.c.Height > base.c.Height || c.c.Height == base.c.Height && a < base.c.Digest {
			base = c
		}
	}
	return base
}

// stands is branchStands: no Control on the branch of heads[i] since the
// base is by a principal of the base that another head removed or stripped
// of a role it had in the base.
func (d *specDAG) stands(i int, heads []digest.Digest, base *specNode) bool {
	b := &base.c.Control
	for a := range d.node(heads[i]).anc {
		if base.anc[a] {
			continue
		}
		author := d.node(a).c.Author
		if !modelPrincipal(b, author) {
			continue
		}
		for k, h := range heads {
			if k != i && !keepsRoles(b, &d.node(h).c.Control, author) {
				return false
			}
		}
	}
	return true
}

func keepsRoles(b, o *wsp.Control, device signing.DeviceID) bool {
	if !modelPrincipal(o, device) {
		return false
	}
	for _, x := range b.Bindings {
		if x.Device == device && !slices.Contains(o.Bindings, x) {
			return false
		}
	}
	return true
}

func anyOf(cs []*wsp.Control, f func(*wsp.Control) bool) bool { return slices.ContainsFunc(cs, f) }

// noWider is joinNoWider: a join lets nobody read, be an admin or be a
// principal where no parent did.
func (j *specJoin) noWider(resources []string) *specFailure {
	for _, p := range j.m.Principals {
		if !anyOf(j.parents, func(c *wsp.Control) bool { return modelPrincipal(c, p.ID) }) {
			return failed("join-no-wider", "%s is a principal of no parent", p.ID)
		}
		if specAdmin(j.m, p.ID) && !anyOf(j.parents, func(c *wsp.Control) bool { return specAdmin(c, p.ID) }) {
			return failed("join-no-wider", "%s is an admin of no parent", p.ID)
		}
		for _, r := range resources {
			if modelReads(j.m, p.ID, r) && !anyOf(j.parents, func(c *wsp.Control) bool { return modelReads(c, p.ID, r) }) {
				return failed("join-no-wider", "%s reads %s, which no parent let it", p.ID, r)
			}
		}
	}
	return nil
}

// removalWins: a principal or admin of the base that a standing branch
// removed is not one in the join.
func (j *specJoin) removalWins() *specFailure {
	for _, p := range j.base.Principals {
		id := p.ID
		if modelPrincipal(j.m, id) && anyOf(j.standing, func(c *wsp.Control) bool { return !modelPrincipal(c, id) }) {
			return failed("removal-wins", "%s stays a principal though a standing branch removed it", id)
		}
		if specAdmin(j.base, id) && specAdmin(j.m, id) && anyOf(j.standing, func(c *wsp.Control) bool { return !specAdmin(c, id) }) {
			return failed("removal-wins", "%s stays an admin though a standing branch took that away", id)
		}
	}
	return nil
}

// revokedChangesNothing: whatever the join adds to its base or takes away
// from it comes from a branch that stands.
func (j *specJoin) revokedChangesNothing(resources []string) *specFailure {
	for _, p := range j.m.Principals {
		id := p.ID
		if !modelPrincipal(j.base, id) && !anyOf(j.standing, func(c *wsp.Control) bool { return modelPrincipal(c, id) }) {
			return failed("revoked-changes-nothing", "%s was added by no standing branch", id)
		}
		if !specAdmin(j.base, id) && specAdmin(j.m, id) && !anyOf(j.standing, func(c *wsp.Control) bool { return specAdmin(c, id) }) {
			return failed("revoked-changes-nothing", "%s was made an admin by no standing branch", id)
		}
		if specAdmin(j.base, id) && !specAdmin(j.m, id) && !anyOf(j.standing, func(c *wsp.Control) bool { return !specAdmin(c, id) }) {
			return failed("revoked-changes-nothing", "%s lost admin on no standing branch", id)
		}
		for _, r := range resources {
			if modelReads(j.m, id, r) && !modelReads(j.base, id, r) && !anyOf(j.standing, func(c *wsp.Control) bool { return modelReads(c, id, r) }) {
				return failed("revoked-changes-nothing", "%s reads %s through no standing branch", id, r)
			}
		}
	}
	for _, p := range j.base.Principals {
		id := p.ID
		if !modelPrincipal(j.m, id) && !anyOf(j.standing, func(c *wsp.Control) bool { return !modelPrincipal(c, id) }) {
			return failed("revoked-changes-nothing", "%s was removed by no standing branch", id)
		}
	}
	return nil
}
