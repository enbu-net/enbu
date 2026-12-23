package policy

import (
	"fmt"
	"slices"
	"testing"
)

func fixtureHolderDecision(n, envs int) *Decision {
	d := &Decision{
		listed:   make(map[string]bool, envs),
		Grants:   make([]Grant, 0, n*(envs+1)+1),
		unlisted: make([]Grant, 0, n),
	}
	for i := range envs {
		d.listed[fmt.Sprintf("env%04d", i)] = true
	}
	for i := range n {
		id := fmt.Sprintf("device%04d", i)
		for j := range envs {
			target := Target{Env: fmt.Sprintf("env%04d", j)}
			d.Grants = append(d.Grants, Grant{Device: id, Action: EnvRead, Target: target})
		}
		d.Grants = append(d.Grants, Grant{Device: id, Action: PolicyChange})
		d.unlisted = append(d.unlisted, Grant{Device: id, Action: EnvRead, Target: Target{Env: UnlistedEnv}})
	}
	if n > 0 {
		d.Grants = append(d.Grants, Grant{Device: fmt.Sprintf("device%04d", n-1), Action: RoleAssign, Target: Target{Role: "reader"}})
	}
	slices.SortFunc(d.Grants, compareGrants)
	return d
}

func TestHasHolderMatchesHolders(t *testing.T) {
	t.Parallel()
	for _, n := range []int{0, 1, 5} {
		d := fixtureHolderDecision(n, 3)
		for _, target := range []Target{{}, {Env: "env0000"}, {Env: "env0002"}, {Env: "unknown"}, {Env: UnlistedEnv}, {Device: "device0000"}, {Role: "reader"}, {Env: "env0000", Device: "device0000"}} {
			for _, action := range []Action{EnvRead, EnvWrite, PolicyChange, MemberApprove, RoleAssign} {
				if got, want := d.HasHolder(action, target), len(d.Holders(action, target)) != 0; got != want {
					t.Fatalf("action %v target %+v n %d: %v != %v", action, target, n, got, want)
				}
			}
		}
	}
}

var holderExists bool

func BenchmarkHolderExistence(b *testing.B) {
	d := fixtureHolderDecision(1000, 3)
	for _, target := range []Target{{Env: "env0000"}, {Env: "unknown"}, {Env: "env0002", Device: "absent"}} {
		b.Run(fmt.Sprint(target), func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				holderExists = d.HasHolder(EnvRead, target)
			}
		})
		b.Run(fmt.Sprintf("list/%v", target), func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				holderExists = len(d.Holders(EnvRead, target)) != 0
			}
		})
	}
}
