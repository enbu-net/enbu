package cli

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/enbu-net/enbu/pkg/policy"
)

func TestPolicyShowCheckAndSet(t *testing.T) {
	alice := newFounder(t)
	shown := executeJSON(t, NewWithApp("test", alice), "policy", "show", "--json")
	if got := stringField(t, objectField(t, shown, "data"), "policy"); got != string(policy.DefaultSource()) {
		t.Fatal("policy show does not print the default policy")
	}
	// The founder stops being able to migrate storage.
	narrower := bytes.Replace(policy.DefaultSource(), []byte(`{"member.approve", "policy.change", "storage.migrate"}`), []byte(`{"member.approve", "policy.change"}`), 1)
	path := filepath.Join(t.TempDir(), "policy.rego")
	if err := os.WriteFile(path, narrower, 0o600); err != nil {
		t.Fatal(err)
	}
	checked := executeJSON(t, NewWithApp("test", alice), "policy", "check", path, "--json")
	change := objectField(t, objectField(t, checked, "data"), "change")
	if lost, _ := change["lost"].([]any); len(lost) != 1 || lost[0].(map[string]any)["action"] != "storage.migrate" {
		t.Fatalf("change = %v", change)
	}
	if _, err := executeJSONResult(t, NewWithApp("test", alice), "policy", "set", path, "--json"); err == nil {
		t.Fatal("policy set --json without --yes changed the policy")
	}
	executeJSON(t, NewWithApp("test", alice), "policy", "set", path, "--yes", "--json")
	shown = executeJSON(t, NewWithApp("test", alice), "policy", "show", "--json")
	if got := stringField(t, objectField(t, shown, "data"), "policy"); got != string(narrower) {
		t.Fatal("policy set did not replace the policy")
	}
}

func TestPolicySetShowsTheChangeAndAsks(t *testing.T) {
	alice := newFounder(t)
	narrower := bytes.Replace(policy.DefaultSource(), []byte(`{"member.approve", "policy.change", "storage.migrate"}`), []byte(`{"member.approve", "policy.change"}`), 1)
	path := filepath.Join(t.TempDir(), "policy.rego")
	if err := os.WriteFile(path, narrower, 0o600); err != nil {
		t.Fatal(err)
	}
	var out, errOut bytes.Buffer
	cmd := NewWithApp("test", alice)
	cmd.SetOut(&out)
	cmd.SetErr(&errOut)
	cmd.SetIn(strings.NewReader("n\n"))
	cmd.SetArgs([]string{"policy", "set", path})
	if err := cmd.Execute(); err == nil {
		t.Fatal("declining did not cancel")
	}
	if !strings.Contains(out.String(), "Loses:") || !strings.Contains(out.String(), "storage.migrate") {
		t.Fatalf("output = %q", out.String())
	}
}

func TestMemberRoleAndRestrict(t *testing.T) {
	alice := newFounder(t)
	bob := newJoiner(t, alice)
	deviceID, _ := requestJoin(t, bob)
	executeJSON(t, NewWithApp("test", alice), "member", "approve", "--device", deviceID, "--json")
	roles := list(t, alice, "member", "roles", "--json")
	if len(roles) != 4 {
		t.Fatalf("roles = %v", roles)
	}
	executeJSON(t, NewWithApp("test", alice), "switch", "--restrict", "default", "--json")
	executeJSON(t, NewWithApp("test", alice), "member", "role", "viewer", "--device", deviceID, "--env", "default", "--json")
	var bobRoles []any
	for _, m := range list(t, alice, "member", "list", "--json") {
		if m.(map[string]any)["device_id"] == deviceID {
			bobRoles, _ = m.(map[string]any)["roles"].([]any)
		}
	}
	if len(bobRoles) != 2 {
		t.Fatalf("bob's roles = %v", bobRoles)
	}
	executeJSON(t, NewWithApp("test", alice), "member", "role", "viewer", "--device", deviceID, "--env", "default", "--remove", "--json")
	executeJSON(t, NewWithApp("test", alice), "switch", "--unrestrict", "default", "--json")
	if _, err := executeJSONResult(t, NewWithApp("test", alice), "member", "role", "nobody", "--device", deviceID, "--json"); err == nil {
		t.Fatal("gave a role the policy does not declare")
	}
}
