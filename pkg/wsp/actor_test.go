package wsp

import (
	"crypto/ed25519"
	"crypto/rand"
	"slices"
	"testing"

	"filippo.io/age"
	"github.com/enbu-net/enbu/pkg/policy"
	"github.com/enbu-net/enbu/pkg/signing"
)

const testWorkspace = "0192f3a0-7c1e-7a55-9d3c-5f6a1b2c3d4e"

type actor struct {
	signer signing.Signer
	p      person
}

// person is a principal and whether it is an admin. Tests build Controls from
// people: everyone is a member of the default policy, and admins are admins
// too.
type person struct {
	Principal
	Admin bool
}

// withPeople returns c listing people, with their roles and, unless c has
// one, the default policy.
func withPeople(c Control, people ...person) Control {
	c.Principals, c.Bindings = nil, nil
	for _, p := range people {
		c.Principals = append(c.Principals, p.Principal)
		c.Bindings = append(c.Bindings, Binding{Device: p.ID, Role: "member"})
		if p.Admin {
			c.Bindings = append(c.Bindings, Binding{Device: p.ID, Role: "admin"})
		}
	}
	if c.Policy == nil {
		c.Policy = policy.DefaultSource()
	}
	return c
}

// peopleOf returns the people c lists.
func peopleOf(c Control) []person {
	out := make([]person, len(c.Principals))
	for i, p := range c.Principals {
		out[i] = person{Principal: p, Admin: c.HasRole(p.ID, "admin")}
	}
	return out
}

func newActor(t *testing.T, admin bool) actor {
	t.Helper()
	_, k, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	s, err := signing.NewSoftwareSigner(k.Seed())
	if err != nil {
		t.Fatal(err)
	}
	id, err := age.GenerateHybridIdentity()
	if err != nil {
		t.Fatal(err)
	}
	return actor{signer: s, p: person{Principal: Principal{ID: s.Public().DeviceID(), Signing: s.Public(), Recipient: id.Recipient().String()}, Admin: admin}}
}

// admit adds p to c with its roles.
func admit(c *Control, p person) {
	c.Principals = append(slices.Clone(c.Principals), p.Principal)
	c.SetBinding(Binding{Device: p.ID, Role: "member"}, true)
	if p.Admin {
		c.SetBinding(Binding{Device: p.ID, Role: "admin"}, true)
	}
}

// keepOnly makes people the principals of c, with their roles.
func keepOnly(c *Control, people ...person) {
	*c = withPeople(*c, people...)
}
