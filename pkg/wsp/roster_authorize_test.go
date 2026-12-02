package wsp

import (
	"errors"
	"testing"

	"github.com/enbu-net/enbu/pkg/policy"
)

// A parent whose policy allows every change but does not decide accepts
// nothing, although AllowChange looks at allow_change alone.
func TestAChangeNeedsAPolicyThatDecides(t *testing.T) {
	t.Parallel()
	alice, bob := newActor(t, true), newActor(t, false)
	broken := []byte(`package enbu

import rego.v1

roles := {"admin": {"scope": "workspace", "title": {"en": "Admin"}, "description": {}}}

grants contains {"device": "nobody", "action": "member.approve", "target": {}}

allow_change := true
`)
	parent := withPeople(Control{Workspace: testWorkspace, Author: alice.p.ID, Policy: broken}, alice.p)
	child := withPeople(Control{Workspace: testWorkspace, Author: alice.p.ID, Policy: broken}, alice.p, bob.p)
	if err := authorizeChild(&parent, &child); !errors.Is(err, ErrInvalid) {
		t.Fatalf("authorizeChild = %v, want ErrInvalid", err)
	}
}

// An environment a Control does not list is answered like any other it does
// not list, as the policy sees policy.UnlistedEnv.
func TestUnlistedEnvironmentsShareOneAnswer(t *testing.T) {
	t.Parallel()
	alice, bob := newActor(t, true), newActor(t, false)
	c := withPeople(Control{Workspace: testWorkspace, Author: alice.p.ID}, alice.p, bob.p)
	for _, env := range []string{"secrets/a", "secrets/b"} {
		ok, err := c.Allows(bob.p.ID, policy.EnvWrite, policy.Target{Env: env})
		if err != nil || !ok {
			t.Fatalf("a member may not write unlisted %s: %v %v", env, ok, err)
		}
	}
	listed := c.WithEnv("secrets/a")
	listed.Envs[0].Labels = []string{"restricted"}
	if ok, _ := listed.Allows(bob.p.ID, policy.EnvWrite, policy.Target{Env: "secrets/a"}); ok {
		t.Fatal("a restricted environment answered as an unlisted one")
	}
	if ok, _ := listed.Allows(bob.p.ID, policy.EnvWrite, policy.Target{Env: "secrets/b"}); !ok {
		t.Fatal("an unlisted environment answered as a restricted one")
	}
}
