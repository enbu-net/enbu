package app

import (
	"bytes"
	"slices"
	"strings"
	"testing"

	"github.com/enbu-net/enbu/pkg/apperr"
	"github.com/enbu-net/enbu/pkg/policy"
)

func hasRole(m MemberInfo, role, env string) bool {
	return slices.Contains(m.Roles, RoleBinding{Role: role, Env: env})
}

func TestRolesComeFromThePolicy(t *testing.T) {
	t.Parallel()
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
	t.Parallel()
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
	// bob may not read default any more, so to bob it does not exist.
	if err := bob.SetRole(bg, bobID, "viewer", "default", true); !apperr.Is(err, apperr.CodeEnvironmentMissing) {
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
	t.Parallel()
	alice := newAlice(t)
	carol := approved(t, alice)
	carolID := mustMember(t, alice, carol).DeviceID
	if err := alice.SetRole(bg, carolID, "admin", "", true); err != nil {
		t.Fatal(err)
	}
	if err := alice.RestrictEnvironment(bg, "default", true); err != nil {
		t.Fatal(err)
	}
	if err := carol.SetRole(bg, carolID, "viewer", "default", true); !apperr.Is(err, apperr.CodeEnvironmentMissing) {
		t.Fatalf("an admin gave itself a restricted environment: %v", err)
	}
	if err := carol.RestrictEnvironment(bg, "default", false); !apperr.Is(err, apperr.CodeEnvironmentMissing) {
		t.Fatalf("an admin lifted a restriction on what it cannot read: %v", err)
	}
}

func TestSetPolicyShowsWhoGainsAndLoses(t *testing.T) {
	t.Parallel()
	alice := newAlice(t)
	bob := approved(t, alice)
	bobID := mustMember(t, alice, bob).DeviceID
	source, err := alice.Policy(bg)
	if err != nil || !bytes.Equal(source, policy.DefaultSource()) {
		t.Fatalf("policy = %q, %v", source, err)
	}
	// Admins approve; members also do under the new policy.
	open := bytes.Replace(source, []byte(`grants contains {"device": d, "action": a, "target": {}} if {
	some d in admins
	d in devices
	some a in workspace_actions_of_admin
}`), []byte(`grants contains {"device": d, "action": a, "target": {}} if {
	some d in admins
	d in devices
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
	// A .env passed by mistake: the message names the line, never the value.
	_, err = alice.CheckPolicy(bg, []byte("package enbu\nimport rego.v1\nTOKEN=ghp_s3cretvalue\n"))
	if msg := apperr.PayloadOf(err).Message; !strings.Contains(msg, "line 3") || strings.Contains(msg, "s3cret") {
		t.Fatalf("message = %q", msg)
	}
	if _, err := alice.SetPolicy(bg, open); err != nil {
		t.Fatal(err)
	}
	if got, _ := alice.Policy(bg); !bytes.Equal(got, open) {
		t.Fatal("the policy was not replaced")
	}
}

// A device that may compact nothing learns nothing about which environments
// exist: a missing one and an existing one give the same refusal.
func TestPurgeRefusalDoesNotTellWhichEnvironmentsExist(t *testing.T) {
	t.Parallel()
	alice := newAlice(t)
	bob := approved(t, alice)
	for _, env := range []string{"default", "nonexistent"} {
		if _, err := bob.CompactHistory(bg, env, 1); !apperr.Is(err, apperr.CodeAccessDenied) {
			t.Errorf("compact %s: %v", env, err)
		}
		if _, err := bob.DeleteEnvironment(bg, env, true); !apperr.Is(err, apperr.CodeAccessDenied) {
			t.Errorf("purge %s: %v", env, err)
		}
	}
	if _, err := bob.PurgeIncarnation(bg, "2b7c7c0e-6d55-4d0e-9a52-8f1f3c1b7a10"); !apperr.Is(err, apperr.CodeAccessDenied) {
		t.Errorf("purge incarnation: %v", err)
	}
}

// A role given on one environment can open compaction of that environment
// alone; the early refusal must not stop it.
func TestEnvironmentRoleCanOpenCompaction(t *testing.T) {
	t.Parallel()
	alice := newAlice(t)
	bob := approved(t, alice)
	bobID := mustMember(t, alice, bob).DeviceID
	source := append(bytes.Clone(policy.DefaultSource()), []byte(`
grants contains {"device": d, "action": "history.compact", "target": {"env": e.id}} if {
	some d in devices
	some e in input.roster.envs
	has_env(d, "editor", e.id)
}
`)...)
	if _, err := alice.SetPolicy(bg, source); err != nil {
		t.Fatal(err)
	}
	if _, err := bob.CompactHistory(bg, "default", 1); !apperr.Is(err, apperr.CodeAccessDenied) {
		t.Fatalf("compact before the role: %v", err)
	}
	if err := alice.SetRole(bg, bobID, "editor", "default", true); err != nil {
		t.Fatal(err)
	}
	if _, err := bob.CompactHistory(bg, "default", 1); err != nil {
		t.Fatalf("an editor of default may compact it: %v", err)
	}
}

// A policy may grant compaction of one named environment; the check before
// resolving the name asks about that environment itself. (A policy can name
// only environments the Control lists: its decision must name roster envs.)
func TestPolicyNamingOneEnvironmentCanOpenCompaction(t *testing.T) {
	t.Parallel()
	alice := newAlice(t)
	bob := approved(t, alice)
	if err := alice.CreateEnvironment(bg, "staging"); err != nil {
		t.Fatal(err)
	}
	if err := alice.AddVariable(bg, Env("staging"), "", "KEY", "v"); err != nil {
		t.Fatal(err)
	}
	// Restricting and lifting it lists staging in the Control.
	if err := alice.RestrictEnvironment(bg, "staging", true); err != nil {
		t.Fatal(err)
	}
	if err := alice.RestrictEnvironment(bg, "staging", false); err != nil {
		t.Fatal(err)
	}
	envs, err := alice.ListEnvironments(bg)
	if err != nil {
		t.Fatal(err)
	}
	resource := ""
	for _, e := range envs {
		if e.Name == "staging" {
			resource = "secrets/" + e.Incarnation
		}
	}
	source := append(bytes.Clone(policy.DefaultSource()), []byte(`
grants contains {"device": d, "action": "history.compact", "target": {"env": "`+resource+`"}} if {
	some d in devices
	has(d, "member")
}
`)...)
	if _, err := alice.SetPolicy(bg, source); err != nil {
		t.Fatal(err)
	}
	if _, err := bob.CompactHistory(bg, "staging", 1); err != nil {
		t.Fatalf("the policy lets members compact staging: %v", err)
	}
	if _, err := bob.CompactHistory(bg, "default", 1); !apperr.Is(err, apperr.CodeAccessDenied) {
		t.Fatalf("compact default: %v", err)
	}
}

// A policy can grant both actions separately but refuse their combination.
func TestPurgeChecksCombinedGrantBeforePublishingTombstone(t *testing.T) {
	t.Parallel()
	alice := newAlice(t)
	if err := alice.CreateEnvironment(bg, "staging"); err != nil {
		t.Fatal(err)
	}
	if err := alice.AddVariable(bg, Env("staging"), "", "KEEP", "yes"); err != nil {
		t.Fatal(err)
	}
	source := bytes.Replace(policy.DefaultSource(), []byte("allow_change if {"), []byte("allow_change if {\n    not compact_change"), 1)
	source = append(source, []byte("\ncompact_change if { some r in input.change.required; r.action == \"history.compact\" }\n")...)
	if _, err := alice.SetPolicy(bg, source); err != nil {
		t.Fatal(err)
	}
	if _, err := alice.DeleteEnvironment(bg, "staging", true); !apperr.Is(err, apperr.CodeAccessDenied) {
		t.Fatalf("purge = %v", err)
	}
	envs, err := alice.ListEnvironments(bg)
	if err != nil {
		t.Fatal(err)
	}
	for _, env := range envs {
		if env.Name == "staging" {
			return
		}
	}
	t.Fatal("purge removed the environment before checking the combined grant")
}
