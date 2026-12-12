package repository

import (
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

func (c *Controls) approvedGrant(id artifact.Digest, g *historyGrant) bool {
	for _, v := range c.grantChildren[g.Control] {
		if v.control.Author != g.Author {
			continue
		}
		if _, found := slices.BinarySearchFunc(v.control.Grants, id, artifact.CompareDigest); found {
			return true
		}
	}
	return false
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
	readers := map[string]bool{}
	for _, name := range origin.decision.Readers(scopeName(scope)) {
		readers[name] = true
	}
	for _, p := range origin.control.Members {
		if readers[deviceName(p.Device)] {
			plan.Readers = append(plan.Readers, Reader{Device: p.Device, Recipient: p.Recipient})
		}
	}
	return plan, manager, nil
}
