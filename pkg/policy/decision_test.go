package policy

import (
	"errors"
	"slices"
	"testing"

	"github.com/open-policy-agent/opa/v1/ast"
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

func TestReadGrantsKeepsIndependentEntries(t *testing.T) {
	t.Parallel()
	input := ast.MustParseTerm(`[
		{"device": "dev", "action": "env.read", "target": {"env": "dev-env"}},
		{"device": "admin", "action": "member.approve", "target": {}},
		{"device": "admin", "action": "env.write", "target": {"env": "prod"}}
	]`)
	want := []Grant{
		{Device: "dev", Action: EnvRead, Target: Target{Env: "dev-env"}},
		{Device: "admin", Action: MemberApprove},
		{Device: "admin", Action: EnvWrite, Target: Target{Env: "prod"}},
	}
	ix := team().index()
	got, err := readGrants(input.Value, ix)
	if err != nil || !slices.Equal(got, want) {
		t.Fatalf("readGrants = %v, %v; want %v", got, err, want)
	}
	bad := ast.MustParseTerm(`[{"device": "dev", "action": "env.read", "target": {"env": "dev-env"}}, {"device": 1}]`)
	if got, err := readGrants(bad.Value, ix); got != nil || !errors.Is(err, ErrInvalidDecision) {
		t.Fatalf("malformed array returned %v, %v", got, err)
	}
	for _, input := range []string{`[]`, `set()`, `null`} {
		got, err := readGrants(ast.MustParseTerm(input).Value, ix)
		if err != nil || len(got) != 0 || (got == nil) != (input == "null") {
			t.Fatalf("empty %s returned %v, %v", input, got, err)
		}
	}
}

func TestReadGrantObjectMatchesFields(t *testing.T) {
	t.Parallel()
	ix := team().index()
	for _, d := range []string{`"admin"`, `null`, `1`, `[]`} {
		for _, a := range []string{`"env.read"`, `"member.approve"`, `"unknown"`, `null`, `true`} {
			for _, target := range []string{`{}`, `{"env":"prod"}`, `{"device":"dev"}`, `{"role":"admin","env":"dev-env"}`, `{"env":null}`, `{"env":4}`, `{"other":"x"}`, `{1:"x"}`, `null`} {
				value := ast.MustParseTerm(`{"device":` + d + `,"action":` + a + `,"target":` + target + `}`).Value
				var want, got Grant
				old := readGrantFields(value, ix, &want)
				err := readGrant(value, ix, &got)
				if (old == nil) != (err == nil) || old != nil && old.Error() != err.Error() || old == nil && got != want {
					t.Fatalf("grant %v: got %v %v, want %v %v", value, got, err, want, old)
				}
			}
		}
	}
}
