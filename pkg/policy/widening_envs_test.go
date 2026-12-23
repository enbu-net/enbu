package policy

import (
	"fmt"
	"maps"
	"math/rand/v2"
	"slices"
	"testing"
)

func eachNewGrantReference(d *Decision, action Action, others []*Decision, yield func(device, env string) bool) {
	isNew := func(device, env string) bool {
		target := Target{Env: env}
		return !slices.ContainsFunc(others, func(o *Decision) bool { return o.Allowed(device, action, target) })
	}
	for _, g := range d.Grants {
		if g.Action == action && isNew(g.Device, g.Target.Env) && !yield(g.Device, g.Target.Env) {
			return
		}
	}
	envs := []string{UnlistedEnv}
	for _, o := range others {
		for env := range o.listed {
			if !d.listed[env] && !slices.Contains(envs, env) {
				envs = append(envs, env)
			}
		}
	}
	slices.Sort(envs)
	for _, g := range d.unlisted {
		if g.Action != action {
			continue
		}
		for _, env := range envs {
			if isNew(g.Device, env) && !yield(g.Device, env) {
				return
			}
		}
	}
}

func TestNewGrantEnvironmentUnionPreservesOrder(t *testing.T) {
	t.Parallel()
	r := rand.New(rand.NewPCG(27, 11))
	gen := func() *Decision {
		d := &Decision{listed: map[string]bool{}}
		for e := range 24 {
			if r.Uint32N(2) == 0 {
				d.listed[fmt.Sprintf("env-%02d", e)] = true
			}
		}
		for n := range 4 {
			device := fmt.Sprintf("device-%02d", n)
			for _, e := range slices.Sorted(maps.Keys(d.listed)) {
				if r.Uint32N(4) == 0 {
					d.Grants = append(d.Grants, Grant{Device: device, Action: EnvRead, Target: Target{Env: e}})
					if r.Uint32N(2) == 0 {
						d.Grants = append(d.Grants, Grant{Device: device, Action: EnvWrite, Target: Target{Env: e}})
					}
				}
			}
			if r.Uint32N(3) == 0 {
				d.unlisted = append(d.unlisted, Grant{Device: device, Action: EnvRead, Target: Target{Env: UnlistedEnv}})
				if r.Uint32N(2) == 0 {
					d.unlisted = append(d.unlisted, Grant{Device: device, Action: EnvWrite, Target: Target{Env: UnlistedEnv}})
				}
			}
		}
		slices.SortFunc(d.Grants, compareGrants)
		slices.SortFunc(d.unlisted, compareGrants)
		return d
	}
	type pair struct{ device, env string }
	for range 300 {
		d := gen()
		previous := []*Decision{gen(), gen(), gen()}
		for _, others := range [][]*Decision{nil, previous[:1], previous} {
			for _, action := range []Action{EnvRead, EnvWrite} {
				for _, limit := range []int{1, 7, 1000} {
					var want, got []pair
					eachNewGrantReference(d, action, others, func(device, env string) bool {
						want = append(want, pair{device, env})
						return len(want) < limit
					})
					d.eachNewGrant(action, others, func(device, env string) bool {
						got = append(got, pair{device, env})
						return len(got) < limit
					})
					if !slices.Equal(got, want) {
						t.Fatalf("new grants/order mismatch: %v != %v", got, want)
					}
				}
			}
		}
	}
}

func BenchmarkNewGrantEnvironmentUnion(b *testing.B) {
	old := &Decision{listed: map[string]bool{}}
	for e := range 4096 {
		old.listed[fmt.Sprintf("environment-%04d", e)] = true
	}
	now := &Decision{unlisted: []Grant{{Device: "member", Action: EnvRead, Target: Target{Env: UnlistedEnv}}}}
	for _, others := range [][]*Decision{{old}, {old, old, old}} {
		b.Run(fmt.Sprintf("previous=%d", len(others)), func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				count := 0
				now.EachNewReader(others, func(_, _ string) bool { count++; return true })
				if count != 4097 {
					b.Fatal(count)
				}
			}
		})
	}
}
