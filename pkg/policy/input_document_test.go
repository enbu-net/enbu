package policy

import (
	"context"
	"encoding/json"
	"math/rand/v2"
	"testing"

	"github.com/open-policy-agent/opa/v1/ast"
	"github.com/open-policy-agent/opa/v1/rego"
)

func TestParsedPolicyInputMatchesOriginalJSONDocument(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	p := compileDefault(t)
	query, err := rego.New(rego.Query("input")).PrepareForEval(ctx)
	if err != nil {
		t.Fatal(err)
	}
	some := team()
	some.Devices[0].Name = "名前😀\xff\xfe\x00"
	some.Envs[0].Labels = nil
	for _, roster := range []Roster{{}, {Devices: []Device{}, Bindings: []Binding{}, Envs: []Env{}}, some, bigRoster(1000)} {
		for _, change := range []*Change{nil, {}, {Required: []Request{}, Signers: []string{}}, {Required: []Request{{Action: EnvRead, Target: Target{Env: "dev"}}, {Action: MemberApprove}}, Signers: []string{"device-0000"}}} {
			in := input{Roster: roster, Change: change}
			got, err := p.run(ctx, query, in, rego.EvalGenerateJSON(keepTerm))
			if err != nil {
				t.Fatal(err)
			}
			in.Roster = withUnlisted(in.Roster)
			raw, err := json.Marshal(in)
			if err != nil {
				t.Fatal(err)
			}
			var doc any
			if err := json.Unmarshal(raw, &doc); err != nil {
				t.Fatal(err)
			}
			want, err := query.Eval(ctx, rego.EvalInput(doc), rego.EvalGenerateJSON(keepTerm))
			if err != nil {
				t.Fatal(err)
			}
			if len(got) != 1 || len(want) != 1 || len(got[0].Expressions) != 1 || len(want[0].Expressions) != 1 {
				t.Fatal("input query did not return the single document")
			}
			a, aok := got[0].Expressions[0].Value.(*ast.Term)
			b, bok := want[0].Expressions[0].Value.(*ast.Term)
			if !aok || !bok || !a.Equal(b) {
				t.Fatal("policy sees a different input document")
			}
		}
	}
}

// The native input document must preserve JSON's exact behavior, including invalid
// UTF-8, omission, null, nonempty and empty arrays, even outside valid rosters.
func TestInputDocumentMatchesJSONForArbitraryStrings(t *testing.T) {
	t.Parallel()
	r := rand.New(rand.NewPCG(41, 73))
	str := func() string {
		values := []string{"", "日本語", "\u0000\n", "\xff\xfe\xff", "a\xffb", "é", "e\u0301", "device", "dev", "\u2028", "<>&"}
		return values[r.IntN(len(values))]
	}
	strs := func() []string {
		if r.IntN(3) == 0 {
			return nil
		}
		out := make([]string, r.IntN(5))
		for i := range out {
			out[i] = str()
		}
		return out
	}
	for range 300 {
		var in input
		if r.IntN(3) != 0 {
			in.Roster.Devices = make([]Device, r.IntN(5))
			for i := range in.Roster.Devices {
				in.Roster.Devices[i] = Device{ID: str(), Name: str()}
			}
		}
		if r.IntN(3) != 0 {
			in.Roster.Bindings = make([]Binding, r.IntN(5))
			for i := range in.Roster.Bindings {
				in.Roster.Bindings[i] = Binding{Device: str(), Role: str(), Env: str()}
			}
		}
		if r.IntN(3) != 0 {
			in.Roster.Envs = make([]Env, r.IntN(5))
			for i := range in.Roster.Envs {
				in.Roster.Envs[i] = Env{ID: str(), Labels: strs()}
			}
		}
		if r.IntN(3) != 0 {
			in.Change = &Change{Signers: strs()}
			if r.IntN(3) != 0 {
				in.Change.Required = make([]Request, r.IntN(5))
				for i := range in.Change.Required {
					in.Change.Required[i] = Request{Action: Action(str()), Target: Target{Env: str(), Device: str(), Role: str()}}
				}
			}
		}
		raw, err := json.Marshal(in)
		if err != nil {
			t.Fatal(err)
		}
		var doc any
		if err := json.Unmarshal(raw, &doc); err != nil {
			t.Fatal(err)
		}
		want, err := ast.InterfaceToValue(doc)
		if err != nil {
			t.Fatal(err)
		}
		got, err := ast.InterfaceToValue(inputDocument(in))
		if err != nil {
			t.Fatal(err)
		}
		if ast.Compare(got, want) != 0 {
			t.Fatalf("input term differs from JSON: %s", raw)
		}
	}
}

func BenchmarkPolicyInputDocument(b *testing.B) {
	p, err := Compile(context.Background(), DefaultSource())
	if err != nil {
		b.Fatal(err)
	}
	query, err := rego.New(rego.Query("true")).PrepareForEval(context.Background())
	if err != nil {
		b.Fatal(err)
	}
	in := input{Roster: bigRoster(1000)}
	b.ReportAllocs()
	for b.Loop() {
		if _, err := p.run(context.Background(), query, in); err != nil {
			b.Fatal(err)
		}
	}
}
