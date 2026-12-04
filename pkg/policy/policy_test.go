package policy

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

var update = flag.Bool("update", false, "rewrite golden files")

func compileDefault(t *testing.T) *Policy {
	t.Helper()
	p, err := Compile(t.Context(), DefaultSource())
	if err != nil {
		t.Fatalf("compile default policy: %v", err)
	}
	return p
}

func compile(t *testing.T, src string) *Policy {
	t.Helper()
	p, err := Compile(t.Context(), []byte(src))
	if err != nil {
		t.Fatalf("compile: %v", err)
	}
	return p
}

// team is a workspace with an admin who is also a member, a plain member, a
// device with no workspace role, an open environment and a restricted one.
func team() Roster {
	return Roster{
		Devices: []Device{{ID: "admin", Name: "Admin"}, {ID: "dev", Name: "Dev"}, {ID: "ops", Name: "Ops"}, {ID: "guest", Name: "Guest"}},
		Bindings: []Binding{
			{Device: "admin", Role: "admin"},
			{Device: "admin", Role: "member"},
			{Device: "dev", Role: "member"},
			{Device: "ops", Role: "editor", Env: "prod"},
			{Device: "guest", Role: "viewer", Env: "prod"},
		},
		Envs: []Env{{ID: "dev-env", Labels: []string{}}, {ID: "prod", Labels: []string{"restricted"}}},
	}
}

func evaluate(t *testing.T, p *Policy, r Roster) *Decision {
	t.Helper()
	d, err := p.Evaluate(t.Context(), r)
	if err != nil {
		t.Fatalf("evaluate: %v", err)
	}
	return d
}

func TestDefaultPolicyEnvironmentAccess(t *testing.T) {
	t.Parallel()
	d := evaluate(t, compileDefault(t), team())
	tests := []struct {
		device string
		action Action
		env    string
		want   bool
	}{
		{"admin", EnvRead, "dev-env", true},
		{"dev", EnvRead, "dev-env", true},
		{"dev", EnvWrite, "dev-env", true},
		{"ops", EnvRead, "dev-env", false}, // no workspace role
		{"admin", EnvRead, "prod", false},  // being admin gives no access
		{"dev", EnvRead, "prod", false},
		{"ops", EnvRead, "prod", true},
		{"ops", EnvWrite, "prod", true},
		{"guest", EnvRead, "prod", true},
		{"guest", EnvWrite, "prod", false},
		{"admin", EnvPurge, "dev-env", true},
		{"admin", EnvPurge, "prod", false},
		{"dev", EnvPurge, "dev-env", false},
	}
	for _, tt := range tests {
		if got := d.Allowed(tt.device, tt.action, Target{Env: tt.env}); got != tt.want {
			t.Errorf("%s %s %s = %v, want %v", tt.device, tt.action, tt.env, got, tt.want)
		}
	}
	if got, want := d.Readers("prod"), []string{"guest", "ops"}; !slices.Equal(got, want) {
		t.Errorf("Readers(prod) = %v, want %v", got, want)
	}
}

func TestDefaultPolicyRolesOfAnEnvironmentNeedItsReader(t *testing.T) {
	t.Parallel()
	r := team()
	d := evaluate(t, compileDefault(t), r)
	if d.Allowed("admin", RoleAssign, Target{Role: "viewer", Env: "prod"}) {
		t.Error("an admin who cannot read prod may hand out its roles")
	}
	if !d.Allowed("admin", RoleAssign, Target{Role: "viewer", Env: "dev-env"}) {
		t.Error("an admin who reads dev-env may not hand out its roles")
	}
	if !d.Allowed("admin", RoleAssign, Target{Role: "member"}) {
		t.Error("an admin may not give the member role")
	}
	if d.Allowed("dev", RoleAssign, Target{Role: "member"}) {
		t.Error("a member may give roles")
	}

	r.Bindings = append(r.Bindings, Binding{Device: "admin", Role: "viewer", Env: "prod"})
	d = evaluate(t, compileDefault(t), r)
	if !d.Allowed("admin", RoleAssign, Target{Role: "editor", Env: "prod"}) {
		t.Error("an admin who reads prod may not hand out its roles")
	}
}

func TestDefaultPolicyDeclaresRoles(t *testing.T) {
	t.Parallel()
	d := evaluate(t, compileDefault(t), team())
	var names []string
	for _, r := range d.Roles {
		names = append(names, r.Name)
		if r.Title["ja"] == "" || r.Description["en"] == "" || r.Description["ja"] == "" {
			t.Errorf("role %s lacks a title or description", r.Name)
		}
	}
	if want := []string{"admin", "editor", "member", "viewer"}; !slices.Equal(names, want) {
		t.Errorf("roles = %v, want %v", names, want)
	}
	if r, _ := d.Role("viewer"); r.Scope != ScopeEnv {
		t.Errorf("viewer scope = %q", r.Scope)
	}
}

func TestDefaultPolicyAllowChange(t *testing.T) {
	t.Parallel()
	p := compileDefault(t)
	r := team()
	approve := []Request{{Action: MemberApprove}}
	tests := []struct {
		name     string
		required []Request
		signers  []string
		want     bool
	}{
		{"admin approves", approve, []string{"admin"}, true},
		{"member approves", approve, []string{"dev"}, false},
		{"stranger signs", approve, []string{"nobody"}, false},
		{"every action needs a signer allowed it", []Request{{Action: MemberApprove}, {Action: EnvWrite, Target: Target{Env: "prod"}}}, []string{"admin"}, false},
		{"two signers cover two actions", []Request{{Action: MemberApprove}, {Action: EnvWrite, Target: Target{Env: "prod"}}}, []string{"admin", "ops"}, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got, err := p.AllowChange(t.Context(), r, Change{Required: tt.required, Signers: tt.signers})
			if err != nil {
				t.Fatal(err)
			}
			if got != tt.want {
				t.Errorf("AllowChange = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestAllowChangeRejectsMalformedChanges(t *testing.T) {
	t.Parallel()
	p := compileDefault(t)
	for _, c := range []Change{
		{Signers: []string{"admin"}},
		{Required: []Request{{Action: MemberApprove}}},
		{Required: []Request{{Action: "env.steal"}}, Signers: []string{"admin"}},
		{Required: []Request{{Action: EnvRead}}, Signers: []string{"admin"}},
		{Required: []Request{{Action: MemberApprove, Target: Target{Env: "x"}}}, Signers: []string{"admin"}},
	} {
		if _, err := p.AllowChange(t.Context(), team(), c); err == nil {
			t.Errorf("AllowChange(%+v) accepted a malformed change", c)
		}
	}
}

const quorumPolicy = `package enbu

import rego.v1

roles := {"admin": {"scope": "workspace", "title": {"en": "Admin"}, "description": {}}}

grants contains {"device": b.device, "action": "policy.change", "target": {}} if {
	some b in input.roster.bindings
	b.role == "admin"
}

# Two different admins must sign a policy change.
allow_change if {
	admins := {s | some s in input.change.signers; {"device": s, "action": "policy.change", "target": {}} in grants}
	count(admins) >= 2
}
`

func TestCustomPolicyCanRequireTwoSigners(t *testing.T) {
	t.Parallel()
	p := compile(t, quorumPolicy)
	r := Roster{
		Devices:  []Device{{ID: "a"}, {ID: "b"}},
		Bindings: []Binding{{Device: "a", Role: "admin"}, {Device: "b", Role: "admin"}},
		Envs:     []Env{},
	}
	change := func(signers ...string) Change {
		return Change{Required: []Request{{Action: PolicyChange}}, Signers: signers}
	}
	if ok, err := p.AllowChange(t.Context(), r, change("a")); err != nil || ok {
		t.Errorf("one admin: allowed=%v err=%v, want refused", ok, err)
	}
	if ok, err := p.AllowChange(t.Context(), r, change("a", "a")); err != nil || ok {
		t.Errorf("one admin twice: allowed=%v err=%v, want refused", ok, err)
	}
	if ok, err := p.AllowChange(t.Context(), r, change("a", "b")); err != nil || !ok {
		t.Errorf("two admins: allowed=%v err=%v, want allowed", ok, err)
	}
}

func TestCompileProposedRequiresAllowChange(t *testing.T) {
	t.Parallel()
	const head = "package enbu\n\nimport rego.v1\n\n" +
		`roles := {"admin": {"scope": "workspace", "title": {"en": "Admin"}, "description": {}}}` + "\n\n"
	without := []byte(head + `grants contains {"device": "a", "action": "env.read", "env": "*"}` + "\n")
	if _, err := CompileProposed(t.Context(), without); !errors.Is(err, ErrInvalidPolicy) {
		t.Errorf("proposed without allow_change: err = %v, want ErrInvalidPolicy", err)
	}
	// A Control may already hold such a policy: it still compiles and its
	// grants still answer, so the workspace stays readable.
	stored, err := Compile(t.Context(), without)
	if err != nil {
		t.Fatalf("stored policy: %v", err)
	}
	if ok, err := stored.AllowChange(t.Context(), team(), Change{Required: []Request{{Action: MemberApprove}}, Signers: []string{"admin"}}); err != nil || ok {
		t.Errorf("stored policy allowed=%v err=%v, want refused", ok, err)
	}
	for name, rule := range map[string]string{
		"default": "default allow_change := false\n",
		"if":      "allow_change if input.change.signers[_] == \"admin\"\n",
		"body":    "allow_change if {\n\tsome s in input.change.signers\n\ts == \"admin\"\n}\n",
	} {
		if _, err := CompileProposed(t.Context(), []byte(head+rule)); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// A change allow_change does not answer for is refused.
func TestUndefinedAllowChangeRefusesTheChange(t *testing.T) {
	t.Parallel()
	p := compile(t, `package enbu

import rego.v1

roles := {"admin": {"scope": "workspace", "title": {"en": "Admin"}, "description": {}}}

allow_change if input.change.signers[_] == "nobody"
`)
	ok, err := p.AllowChange(t.Context(), team(), Change{Required: []Request{{Action: MemberApprove}}, Signers: []string{"admin"}})
	if err != nil || ok {
		t.Errorf("allowed=%v err=%v, want refused", ok, err)
	}
}

// generousPolicy lets every admin read and hand out everything, the policy an
// admin who cannot read prod would like to sign.
const generousPolicy = `package enbu

import rego.v1

allow_change := false

roles := {
	"admin": {"scope": "workspace", "title": {"en": "Admin"}, "description": {}},
	"viewer": {"scope": "env", "title": {"en": "Viewer"}, "description": {}},
}

grants contains {"device": b.device, "action": "env.read", "target": {"env": e.id}} if {
	some b in input.roster.bindings
	b.role == "admin"
	some e in input.roster.envs
}

grants contains {"device": b.device, "action": "env.read", "target": {"env": b.env}} if {
	some b in input.roster.bindings
	b.role == "viewer"
}
`

func TestCheckWideningNeedsACurrentReader(t *testing.T) {
	t.Parallel()
	r := team()
	strict := evaluate(t, compileDefault(t), r)
	generous := evaluate(t, compile(t, generousPolicy), r)

	err := CheckWidening(r, strict, generous, []string{"admin"})
	var we *WideningError
	if !errors.As(err, &we) || we.Env != "prod" || we.Device != "admin" {
		t.Fatalf("admin widening prod alone: err = %v, want a WideningError for admin on prod", err)
	}
	if err := CheckWidening(r, strict, generous, []string{"admin", "ops"}); err != nil {
		t.Errorf("signed by a prod reader too: %v", err)
	}
	narrowed := team()
	narrowed.Bindings = slices.DeleteFunc(narrowed.Bindings, func(b Binding) bool { return b.Device == "guest" })
	if err := CheckWidening(r, strict, evaluate(t, compileDefault(t), narrowed), []string{"dev"}); err != nil {
		t.Errorf("narrowing needs no reader: %v", err)
	}
}

func TestCheckWideningExemptsNewEnvironments(t *testing.T) {
	t.Parallel()
	before := team()
	after := team()
	after.Envs = append(after.Envs, Env{ID: "new", Labels: []string{"restricted"}})
	after.Bindings = append(after.Bindings, Binding{Device: "dev", Role: "editor", Env: "new"})
	p := compileDefault(t)
	if err := CheckWidening(before, evaluate(t, p, before), evaluate(t, p, after), []string{"dev"}); err != nil {
		t.Errorf("creating an environment: %v", err)
	}
}

func TestCompileRejects(t *testing.T) {
	t.Parallel()
	head := "package enbu\n\nimport rego.v1\n\n"
	tests := map[string]string{
		"empty":           "",
		"other package":   "package other\n\nroles := {}\n",
		"data import":     head + "import data.other\n\nroles := {}\n",
		"input import":    head + "import input.roster\n\nroles := {}\n",
		"http":            head + `x := http.send({"method": "get", "url": "https://example.com"})` + "\n",
		"clock":           head + "x := time.now_ns()\n",
		"randomness":      head + `x := rand.intn("a", 10)` + "\n",
		"uuid":            head + `x := uuid.rfc4122("a")` + "\n",
		"runtime":         head + "x := opa.runtime()\n",
		"parse error":     head + "roles := {\n",
		"too large":       head + "# " + strings.Repeat("x", MaxSourceBytes) + "\n",
		"dns":             head + `x := net.lookup_ip_addr("example.com")` + "\n",
		"rego v0 syntax":  "package enbu\n\nallow { true }\n",
		"unsafe variable": head + "x if y\n",
	}
	for name, src := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			_, err := Compile(t.Context(), []byte(src))
			if !errors.Is(err, ErrInvalidPolicy) {
				t.Errorf("err = %v, want ErrInvalidPolicy", err)
			}
		})
	}
}

func TestInvalidDecisions(t *testing.T) {
	t.Parallel()
	head := `package enbu

import rego.v1

roles := {"admin": {"scope": "workspace", "title": {"en": "Admin"}, "description": {}}, "viewer": {"scope": "env", "title": {"en": "Viewer"}, "description": {}}}

`
	decisionHead := head + "allow_change := false\n\n"
	tests := map[string]string{
		"no roles":              "package enbu\n\nallow_change := false\n\nx := 1\n",
		"role without title":    "package enbu\n\nallow_change := false\n\nroles := {\"admin\": {\"scope\": \"workspace\", \"title\": {}, \"description\": {}}}\n",
		"role with bad scope":   "package enbu\n\nallow_change := false\n\nroles := {\"admin\": {\"scope\": \"team\", \"title\": {\"en\": \"A\"}, \"description\": {}}}\n",
		"role with bad name":    "package enbu\n\nallow_change := false\n\nroles := {\"Admin!\": {\"scope\": \"workspace\", \"title\": {\"en\": \"A\"}, \"description\": {}}}\n",
		"role with extra field": "package enbu\n\nallow_change := false\n\nroles := {\"admin\": {\"scope\": \"workspace\", \"title\": {\"en\": \"A\"}, \"description\": {}, \"secret\": true}}\n",
		"unknown device":        decisionHead + `grants contains {"device": "mallory", "action": "env.read", "target": {"env": "prod"}}`,
		"unknown action":        decisionHead + `grants contains {"device": "admin", "action": "env.steal", "target": {"env": "prod"}}`,
		"unknown environment":   decisionHead + `grants contains {"device": "admin", "action": "env.read", "target": {"env": "nowhere"}}`,
		"wrong target":          decisionHead + `grants contains {"device": "admin", "action": "env.read", "target": {"device": "dev"}}`,
		"undeclared role":       decisionHead + `grants contains {"device": "admin", "action": "role.assign", "target": {"role": "owner"}}`,
		"env role without env":  decisionHead + `grants contains {"device": "admin", "action": "role.assign", "target": {"role": "viewer"}}`,
		"workspace role in env": decisionHead + `grants contains {"device": "admin", "action": "role.assign", "target": {"role": "admin", "env": "prod"}}`,
		"grants not a set":      decisionHead + `grants := 1`,
	}
	for name, src := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			_, err := compile(t, src).Evaluate(t.Context(), team())
			if !errors.Is(err, ErrInvalidDecision) {
				t.Errorf("err = %v, want ErrInvalidDecision", err)
			}
		})
	}

	// AllowChange judges allow_change alone; that the policy decides at all
	// is Evaluate's to say, above.
	approve := Change{Required: []Request{{Action: MemberApprove}}, Signers: []string{"admin"}}
	for name, src := range map[string]string{
		"allow_change not a boolean": head + "allow_change := \"yes\"\n",
		"allow_change null":          head + "allow_change := null\n",
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			if _, err := compile(t, src).AllowChange(t.Context(), team(), approve); !errors.Is(err, ErrInvalidDecision) {
				t.Errorf("err = %v, want ErrInvalidDecision", err)
			}
		})
	}
	if ok, err := compile(t, head+"allow_change := true\n").AllowChange(t.Context(), team(), approve); err != nil || !ok {
		t.Errorf("a valid decision: allowed=%v err=%v, want allowed", ok, err)
	}
}

func TestEvaluateRejectsInvalidRosters(t *testing.T) {
	t.Parallel()
	p := compileDefault(t)
	for name, mutate := range map[string]func(*Roster){
		"duplicate device":      func(r *Roster) { r.Devices = append(r.Devices, r.Devices[0]) },
		"empty device":          func(r *Roster) { r.Devices = append(r.Devices, Device{}) },
		"duplicate environment": func(r *Roster) { r.Envs = append(r.Envs, r.Envs[0]) },
		"binding to stranger":   func(r *Roster) { r.Bindings = append(r.Bindings, Binding{Device: "x", Role: "member"}) },
		"binding to nowhere":    func(r *Roster) { r.Bindings = append(r.Bindings, Binding{Device: "dev", Role: "viewer", Env: "x"}) },
		"bad role name":         func(r *Roster) { r.Bindings = append(r.Bindings, Binding{Device: "dev", Role: "Bad Role"}) },
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			r := team()
			mutate(&r)
			if _, err := p.Evaluate(t.Context(), r); err == nil {
				t.Error("Evaluate accepted an invalid roster")
			}
		})
	}
}

func TestEvaluateStopsWithItsContext(t *testing.T) {
	t.Parallel()
	p := compileDefault(t)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := p.Evaluate(ctx, team()); !errors.Is(err, context.Canceled) {
		t.Errorf("Evaluate after its context ended = %v, want context.Canceled", err)
	}
}

func TestEvaluateStopsAtItsTimeout(t *testing.T) {
	t.Parallel()
	p := compile(t, `package enbu

import rego.v1

roles := {"admin": {"scope": "workspace", "title": {"en": "Admin"}, "description": {}}}

allow_change := false

# Twenty-five million steps, and never true.
slow if {
	some a in numbers.range(1, 5000)
	some b in numbers.range(1, 5000)
	a * b == -1
}
`)
	p.timeout = 50 * time.Millisecond
	start := time.Now()
	_, err := p.Evaluate(t.Context(), team())
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("a slow policy returned %v, want an error naming the deadline", err)
	}
	if errors.Is(err, ErrInvalidDecision) || errors.Is(err, ErrInvalidPolicy) {
		t.Errorf("running out of time read as a verdict on the policy: %v", err)
	}
	if elapsed := time.Since(start); elapsed > 5*time.Second {
		t.Errorf("Evaluate ran %v past a 50ms timeout", elapsed)
	}
}

// TestDefaultPolicyGolden pins the default policy's decision for a fixed
// roster. Every device must decide alike, so a change here (a new OPA, an
// edit of default.rego) must be deliberate: rerun with -update and review
// the diff.
func TestDefaultPolicyGolden(t *testing.T) {
	t.Parallel()
	d := evaluate(t, compileDefault(t), team())
	got, err := json.MarshalIndent(d, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	got = append(got, '\n')
	path := filepath.Join("testdata", "default_decision.golden.json")
	if *update {
		if err := os.WriteFile(path, got, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != string(want) {
		t.Errorf("the default policy decides differently from %s; rerun with -update if that is deliberate.\n got: %s", path, got)
	}
}

func TestEvaluationIsRepeatable(t *testing.T) {
	t.Parallel()
	p := compileDefault(t)
	first, _ := json.Marshal(evaluate(t, p, team()))
	for range 20 {
		again, _ := json.Marshal(evaluate(t, compileDefault(t), team()))
		if string(again) != string(first) {
			t.Fatal("two evaluations of one roster differ")
		}
	}
}

func TestActions(t *testing.T) {
	t.Parallel()
	want := []Action{EnvConfigure, EnvCreate, EnvDelete, EnvPurge, EnvRead, EnvRename, EnvWrite, HistoryCompact,
		MemberApprove, MemberRemove, MemberRename, PolicyChange, RoleAssign, RoleUnassign, StorageMigrate}
	if got := Actions(); !slices.Equal(got, want) {
		t.Errorf("Actions() = %v, want %v", got, want)
	}
}

func TestSourceIsACopy(t *testing.T) {
	t.Parallel()
	p := compileDefault(t)
	src := p.Source()
	src[0] = 'X'
	if p.Source()[0] == 'X' {
		t.Error("Source exposes the policy's own bytes")
	}
	def := DefaultSource()
	def[0] = 'X'
	if DefaultSource()[0] == 'X' {
		t.Error("DefaultSource exposes the embedded bytes")
	}
}
