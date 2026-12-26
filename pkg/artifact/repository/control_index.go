package repository

import (
	"encoding/hex"
	"maps"
	"slices"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/signing"
)

// Controls contains only verified Controls. All branch views share the
// immutable indices built during parent-first graph loading.
type Controls struct {
	Head          *VerifiedControl
	records       map[artifact.Digest]*VerifiedControl
	heads         map[artifact.Digest]bool
	origins       map[epochRef]*VerifiedControl
	grantChildren map[artifact.Digest][]*VerifiedControl
}

type epochRef struct {
	scope artifact.ID
	keys  artifact.Digest
}

func newControls() *Controls {
	return &Controls{
		records:       map[artifact.Digest]*VerifiedControl{},
		heads:         map[artifact.Digest]bool{},
		origins:       map[epochRef]*VerifiedControl{},
		grantChildren: map[artifact.Digest][]*VerifiedControl{},
	}
}

// indexVerified runs once per verified Control, after all its parents.
// A grant names its single parent. A merge cannot itself approve one.
func (c *Controls) indexVerified(v *VerifiedControl) {
	c.records[v.id] = v
	c.heads[v.id] = true
	parents := v.control.Parents
	for _, p := range parents {
		delete(c.heads, p)
	}
	if len(parents) == 1 && len(v.control.Grants) > 0 {
		c.grantChildren[parents[0]] = append(c.grantChildren[parents[0]], v)
	}
	for _, space := range v.control.Spaces {
		if slices.ContainsFunc(parents, func(p artifact.Digest) bool {
			prior := c.records[p].control.space(space.Scope)
			return prior != nil && prior.Keys == space.Keys
		}) {
			continue
		}
		ref := epochRef{scope: space.Scope, keys: space.Keys}
		// Reintroducing a key cannot override the first origin. Keep
		// ambiguity explicit, independent of the order branches arrived.
		if _, duplicate := c.origins[ref]; duplicate {
			c.origins[ref] = nil
		} else {
			c.origins[ref] = v
		}
	}
}

func (c *Controls) Heads() []artifact.Digest {
	return slices.SortedFunc(maps.Keys(c.heads), artifact.CompareDigest)
}

func (c *Controls) withHead(id artifact.Digest) *Controls {
	branch := *c
	branch.Head = c.records[id]
	return &branch
}

// since returns the Controls the head descends from, itself included, that the
// other Control does not.
func (c *Controls) since(other artifact.Digest) []*VerifiedControl {
	seen := map[artifact.Digest]bool{}
	c.ancestry(other, seen)
	return c.ancestry(c.Head.id, seen)
}

// ancestry collects a Control and its ancestors not seen yet, and marks them.
func (c *Controls) ancestry(from artifact.Digest, seen map[artifact.Digest]bool) []*VerifiedControl {
	var out []*VerifiedControl
	path := []artifact.Digest{from}
	for len(path) > 0 {
		v := c.records[path[len(path)-1]]
		path = path[:len(path)-1]
		if v == nil || seen[v.id] {
			continue
		}
		seen[v.id] = true
		out = append(out, v)
		path = append(path, v.control.Parents...)
	}
	return out
}

func (c *Controls) approvedGrant(id artifact.Digest, g *historyGrant) bool {
	return len(c.grantApprovals(id, g)) > 0
}

func (c *Controls) grantApprovals(id artifact.Digest, g *historyGrant) map[artifact.Digest]bool {
	approvals := map[artifact.Digest]bool{}
	for _, v := range c.grantChildren[g.Control] {
		if v.control.Author != g.Author {
			continue
		}
		if _, found := slices.BinarySearchFunc(v.control.Grants, id, artifact.CompareDigest); found {
			approvals[v.id] = true
		}
	}
	return approvals
}

// lapsedGrant reports whether the device left the workspace after the grant
// was approved. A removal ends its grants: approving the device again must not
// bring them back. The grant stands while some line of Controls from the head
// to an approval keeps the device a member, so a removal on a branch that a
// fork resolution did not select does not end it.
func (c *Controls) lapsedGrant(id artifact.Digest, g *historyGrant) bool {
	approvals := c.grantApprovals(id, g)
	seen := map[artifact.Digest]bool{}
	path := []artifact.Digest{c.Head.id}
	for len(path) > 0 {
		v := c.records[path[len(path)-1]]
		path = path[:len(path)-1]
		if v == nil || seen[v.id] || v.control.principal(g.Wrap.Device) == nil {
			continue
		}
		if approvals[v.id] {
			return false
		}
		seen[v.id] = true
		path = append(path, v.control.Parents...)
	}
	return true
}

func (c *Controls) epochOrigin(scope artifact.ID, key artifact.Digest) (*VerifiedControl, error) {
	origin := c.origins[epochRef{scope: scope, keys: key}]
	if origin == nil {
		return nil, artifact.ErrAuthority
	}
	return origin, nil
}

func (c *Controls) epochPlan(scope artifact.ID, key artifact.Digest) (KeyPlan, signing.PublicKey, error) {
	origin, err := c.epochOrigin(scope, key)
	if err != nil {
		return KeyPlan{}, signing.PublicKey{}, err
	}
	return origin.keyPlan(scope)
}

func (origin *VerifiedControl) keyPlan(scope artifact.ID) (KeyPlan, signing.PublicKey, error) {
	plan := KeyPlan{Workspace: origin.Workspace(), Scope: scope, Parents: origin.control.Parents}
	manager, err := origin.Writer(scope, origin.control.Author)
	if err != nil {
		return plan, signing.PublicKey{}, err
	}
	plan.Readers = plannedReaders(origin.control.Members, origin.decision.Readers(scopeName(scope)))
	return plan, manager, nil
}

// plannedReaders intersects device-sorted members with the sorted policy
// holder names. Lowercase fixed-length hex preserves digest byte order;
// comparing encoded member IDs on the stack avoids an allocating map and
// one string allocation per member.
func plannedReaders(members []Principal, names []string) []Reader {
	var out []Reader
	var encoded [2 * len(artifact.Digest{})]byte
	at := 0
	for _, p := range members {
		if at == len(names) {
			break
		}
		hex.Encode(encoded[:], p.Device[:])
		for at < len(names) && names[at] < string(encoded[:]) {
			at++
		}
		if at < len(names) && names[at] == string(encoded[:]) {
			if out == nil {
				out = make([]Reader, 0, min(len(names), len(members)))
			}
			out = append(out, Reader{Device: p.Device, Recipient: p.Recipient})
		}
	}
	return out
}
