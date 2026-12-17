package policy

import (
	"errors"
	"testing"
)

// Grants are read from OPA's values as strictly as JSON read them.
func TestMalformedGrants(t *testing.T) {
	t.Parallel()
	head := `package enbu

import rego.v1

roles := {"admin": {"scope": "workspace", "title": {"en": "Admin"}, "description": {}}}

allow_change := false

`
	for name, src := range map[string]string{
		"grant not an object":  head + `grants contains "admin"`,
		"device not a string":  head + `grants contains {"device": 1, "action": "member.approve", "target": {}}`,
		"unknown field":        head + `grants contains {"device": "admin", "action": "member.approve", "target": {}, "why": "x"}`,
		"unknown target field": head + `grants contains {"device": "admin", "action": "member.approve", "target": {"team": "x"}}`,
		"target not an object": head + `grants contains {"device": "admin", "action": "member.approve", "target": "x"}`,
		"write without read":   head + `grants contains {"device": "dev", "action": "env.write", "target": {"env": "prod"}}`,
		"unlisted write with read elsewhere": head + `grants := [
			{"device": "dev", "action": "env.read", "target": {"env": "dev-env"}},
			{"device": "dev", "action": "env.write", "target": {"env": "*"}}
		]`,
		"roles null": "package enbu\n\nallow_change := false\n\nroles := null\n",
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			if _, err := compile(t, src).Evaluate(t.Context(), team()); !errors.Is(err, ErrInvalidDecision) {
				t.Errorf("err = %v, want ErrInvalidDecision", err)
			}
		})
	}
	// An array of grants reads like a set.
	d := evaluate(t, compile(t, head+`grants := [{"device": "admin", "action": "member.approve", "target": {}}]`), team())
	if !d.Allowed("admin", MemberApprove, Target{}) {
		t.Error("a grant in an array was not read")
	}
}
