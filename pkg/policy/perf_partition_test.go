package policy

import (
	"cmp"
	"context"
	"slices"
	"strings"
	"testing"
)

func TestCompareGrantsPreservesCanonicalOrder(t *testing.T) {
	t.Parallel()
	grants := []Grant{{}, {Device: "a"}, {Device: "aa"}, {Device: "b"},
		{Device: "a", Action: EnvRead}, {Device: "a", Action: EnvWrite},
		{Device: "a", Action: EnvRead, Target: Target{Env: "dev"}},
		{Device: "a", Action: EnvRead, Target: Target{Env: UnlistedEnv}},
		{Device: "a", Action: MemberRemove, Target: Target{Device: "b"}},
		{Device: "a", Action: RoleAssign, Target: Target{Role: "admin"}}}
	for _, a := range grants {
		for _, b := range grants {
			want := cmp.Or(strings.Compare(a.Device, b.Device),
				strings.Compare(string(a.Action), string(b.Action)),
				strings.Compare(a.Target.Env, b.Target.Env),
				strings.Compare(a.Target.Device, b.Target.Device),
				strings.Compare(a.Target.Role, b.Target.Role))
			if got := compareGrants(a, b); got != want {
				t.Fatalf("compare = %d, want %d", got, want)
			}
		}
	}
}

func TestSplitGrantsMatchesOriginalPartition(t *testing.T) {
	t.Parallel()
	listed := []Grant{
		{Device: "a", Action: EnvRead, Target: Target{Env: "dev"}},
		{Device: "b", Action: EnvWrite, Target: Target{Env: "dev"}},
	}
	unlisted := []Grant{
		{Device: "a", Action: EnvWrite, Target: Target{Env: UnlistedEnv}},
		{Device: "b", Action: EnvRead, Target: Target{Env: UnlistedEnv}},
	}
	for _, grants := range [][]Grant{nil, listed, unlisted, append(slices.Clone(listed), unlisted...)} {
		input := slices.Clone(grants)
		slices.SortFunc(input, compareGrants)
		var a, b []Grant
		for _, g := range input {
			if g.Target.Env == UnlistedEnv {
				b = append(b, g)
			} else {
				a = append(a, g)
			}
		}
		d := new(Decision)
		d.splitGrants(input)
		if !slices.Equal(a, d.Grants) || !slices.Equal(b, d.unlisted) || (a == nil) != (d.Grants == nil) || (b == nil) != (d.unlisted == nil) {
			t.Fatal("partition or empty-list representation changed")
		}
	}
}

func TestCanonicalActionKeepsAllNames(t *testing.T) {
	t.Parallel()
	for a := range actionKinds {
		if got := canonicalAction(string(a)); got != a {
			t.Fatalf("action = %q, want %q", got, a)
		}
	}
	if a := canonicalAction("unknown"); a != "unknown" {
		t.Fatal("unknown action was changed")
	}
}

func BenchmarkDecidePrepared(b *testing.B) {
	p, err := Compile(context.Background(), DefaultSource())
	if err != nil {
		b.Fatal(err)
	}
	r := bigRoster(1000)
	out, err := p.eval(context.Background(), input{Roster: r})
	if err != nil {
		b.Fatal(err)
	}
	r = withUnlisted(r)
	b.ReportAllocs()
	for b.Loop() {
		if _, err := decide(r, out); err != nil {
			b.Fatal(err)
		}
	}
}
