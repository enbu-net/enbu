package app

import (
	"bytes"
	"slices"
	"testing"

	"github.com/enbu-net/enbu/pkg/apperr"
	"github.com/enbu-net/enbu/pkg/policy"
)

func hasRole(m MemberInfo, role, env string) bool {
	return slices.Contains(m.Roles, RoleBinding{Role: role, Env: env})
}

func TestRolesComeFromThePolicy(t *testing.T) {
	alice := newAlice(t)
	roles, err := alice.ListRoles(bg)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, r := range roles {
		names = append(names, r.Name)
	}
	if !slices.Equal(names, []string{"admin", "editor", "member", "viewer"}) {
		t.Fatalf("roles = %v", names)
	}
	self := mustMember(t, alice, alice)
	if !self.ManagesMembers || !hasRole(self, "admin", "") || !hasRole(self, "member", "") {
		t.Fatalf("founder roles = %+v", self.Roles)
	}
}

func TestRestrictingAnEnvironmentKeepsItsEditorOnly(t *testing.T) {
	alice := newAlice(t)
	bob := approved(t, alice)
	bobID := mustMember(t, alice, bob).DeviceID
	if err := alice.RestrictEnvironment(bg, "default", true); err != nil {
		t.Fatal(err)
	}
	s, err := alice.openSession(bg)
	if err != nil {
		t.Fatal(err)
	}
	resource := s.resource("default")
	readers := func() []string {
		d, err := s.head.Decision()
		if err != nil {
			t.Fatal(err)
		}
		return d.Readers(resource)
	}
	if got := readers(); !slices.Equal(got, []string{string(s.self())}) {
		t.Fatalf("readers of a restricted environment = %v", got)
	}
	s.Close()
	if !hasRole(mustMember(t, alice, alice), "editor", resource) {
		t.Fatal("restricting did not make alice the editor")
	}
	if err := bob.SetRole(bg, bobID, "viewer", "default", true); !apperr.Is(err, apperr.CodeAccessDenied) {
		t.Fatalf("a member gave itself a role: %v", err)
	}
	if err := alice.SetRole(bg, bobID, "viewer", "default", true); err != nil {
		t.Fatal(err)
	}
	if !hasRole(mustMember(t, alice, bob), "viewer", resource) {
		t.Fatal("bob is not a viewer")
	}
	if err := alice.RestrictEnvironment(bg, "default", false); err != nil {
		t.Fatal(err)
	}
	if err := alice.SetRole(bg, bobID, "viewer", "default", false); err != nil {
		t.Fatal(err)
	}
}

func TestAnAdminWhoCannotReadAnEnvironmentGivesNoRoleOnIt(t *testing.T) {
	alice := newAlice(t)
	carol := approved(t, alice)
	carolID := mustMember(t, alice, carol).DeviceID
	if err := alice.SetRole(bg, carolID, "admin", "", true); err != nil {
		t.Fatal(err)
	}
	if err := alice.RestrictEnvironment(bg, "default", true); err != nil {
		t.Fatal(err)
	}
	if err := carol.SetRole(bg, carolID, "viewer", "default", true); !apperr.Is(err, apperr.CodeAccessDenied) {
		t.Fatalf("an admin gave itself a restricted environment: %v", err)
	}
	if err := carol.RestrictEnvironment(bg, "default", false); !apperr.Is(err, apperr.CodeAccessDenied) {
		t.Fatalf("an admin lifted a restriction on what it cannot read: %v", err)
	}
}

func TestSetPolicyShowsWhoGainsAndLoses(t *testing.T) {
	alice := newAlice(t)
	bob := approved(t, alice)
	bobID := mustMember(t, alice, bob).DeviceID
	source, err := alice.Policy(bg)
	if err != nil || !bytes.Equal(source, policy.DefaultSource()) {
		t.Fatalf("policy = %q, %v", source, err)
	}
	// Admins approve; members also do under the new policy.
	open := bytes.Replace(source, []byte(`grants contains {"device": d, "action": a, "target": {}} if {
	some d in devices
	has(d, "admin")
	some a in workspace_actions_of_admin
}`), []byte(`grants contains {"device": d, "action": a, "target": {}} if {
	some d in devices
	has(d, "admin")
	some a in workspace_actions_of_admin
}

grants contains {"device": d, "action": "member.approve", "target": {}} if {
	some d in devices
	has(d, "member")
}`), 1)
	if bytes.Equal(open, source) {
		t.Fatal("the default policy changed; update the test")
	}
	change, err := alice.CheckPolicy(bg, open)
	if err != nil {
		t.Fatal(err)
	}
	if len(change.Lost) != 0 || len(change.Gained) != 1 || change.Gained[0].DeviceID != bobID || change.Gained[0].Action != "member.approve" {
		t.Fatalf("change = %+v", change)
	}
	if _, err := bob.SetPolicy(bg, open); !apperr.Is(err, apperr.CodeAccessDenied) {
		t.Fatalf("a member replaced the policy: %v", err)
	}
	if _, err := alice.SetPolicy(bg, []byte("package enbu\n\nimport rego.v1\n\nroles := {}\n")); !apperr.Is(err, apperr.CodeInvalidArgument) {
		t.Fatalf("a policy nobody may change: %v", err)
	}
	if _, err := alice.CheckPolicy(bg, []byte("not rego")); !apperr.Is(err, apperr.CodeInvalidArgument) {
		t.Fatalf("a policy that does not compile: %v", err)
	}
	if _, err := alice.SetPolicy(bg, open); err != nil {
		t.Fatal(err)
	}
	if got, _ := alice.Policy(bg); !bytes.Equal(got, open) {
		t.Fatal("the policy was not replaced")
	}
}
