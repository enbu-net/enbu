package policy

import (
	"context"
	"encoding/json"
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
	some.Devices[0].Name = "名前😀\xff"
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
