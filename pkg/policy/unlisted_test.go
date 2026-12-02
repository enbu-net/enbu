package policy

import (
	"context"
	"fmt"
	"slices"
	"testing"
)

// An environment the roster does not list is answered as UnlistedEnv, exactly
// as if the roster listed it unlabeled, and UnlistedEnv never shows among the
// grants.
func TestUnlistedEnvironmentsAnswerAsListedUnlabeledOnes(t *testing.T) {
	t.Parallel()
	p := compileDefault(t)
	d := evaluate(t, p, team())
	listed := team()
	listed.Envs = append(listed.Envs, Env{ID: "new", Labels: []string{}})
	want := evaluate(t, p, listed)
	for _, dev := range listed.Devices {
		for _, a := range Actions() {
			if actionKinds[a] != targetEnv {
				continue
			}
			if got, w := d.Allowed(dev.ID, a, Target{Env: "new"}), want.Allowed(dev.ID, a, Target{Env: "new"}); got != w {
				t.Errorf("%s %s on an unlisted environment = %v, want %v", dev.ID, a, got, w)
			}
		}
	}
	if got, w := d.Readers("new"), want.Readers("new"); !slices.Equal(got, w) {
		t.Errorf("Readers = %v, want %v", got, w)
	}
	if !slices.Equal(d.Readers("new"), d.Readers("another")) {
		t.Error("two unlisted environments are answered differently")
	}
	for _, g := range d.Grants {
		if g.Target.Env == UnlistedEnv {
			t.Fatalf("grant on %s listed: %+v", UnlistedEnv, g)
		}
	}
}

func TestRosterMayNotListTheUnlistedEnvironment(t *testing.T) {
	t.Parallel()
	r := team()
	r.Envs = append(r.Envs, Env{ID: UnlistedEnv, Labels: []string{}})
	if _, err := compileDefault(t).Evaluate(t.Context(), r); err == nil {
		t.Fatal("a roster listing the reserved environment evaluated")
	}
}

// bigRoster is a workspace of n members, three of them admins, with four
// environments.
func bigRoster(n int) Roster {
	r := Roster{Devices: []Device{}, Bindings: []Binding{}, Envs: []Env{}}
	for i := range n {
		id := fmt.Sprintf("device-%04d", i)
		r.Devices = append(r.Devices, Device{ID: id, Name: id})
		if i < 3 {
			r.Bindings = append(r.Bindings, Binding{Device: id, Role: "admin"})
		}
		r.Bindings = append(r.Bindings, Binding{Device: id, Role: "member"})
	}
	for i := range 4 {
		r.Envs = append(r.Envs, Env{ID: fmt.Sprintf("env-%d", i), Labels: []string{}})
	}
	return r
}

func BenchmarkEvaluate(b *testing.B) {
	p, err := Compile(context.Background(), DefaultSource())
	if err != nil {
		b.Fatal(err)
	}
	r := bigRoster(1000)
	for b.Loop() {
		if _, err := p.Evaluate(context.Background(), r); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkAllowChange(b *testing.B) {
	p, err := Compile(context.Background(), DefaultSource())
	if err != nil {
		b.Fatal(err)
	}
	r := bigRoster(1000)
	c := Change{Required: []Request{{Action: MemberApprove}}, Signers: []string{r.Devices[1].ID}}
	for b.Loop() {
		if ok, err := p.AllowChange(context.Background(), r, c); err != nil || !ok {
			b.Fatal(ok, err)
		}
	}
}
