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

func TestHolderChanges(t *testing.T) {
	t.Parallel()
	for _, n := range []int{0, 1, 5} {
		for _, m := range []int{0, 1, 5} {
			for _, shift := range []bool{false, true} {
				d, e := fixtureHolderDecision(n, 3), fixtureHolderDecision(m, 2)
				if shift {
					for i := range e.Grants {
						e.Grants[i].Device += "x"
					}
					for i := range e.unlisted {
						e.unlisted[i].Device += "x"
					}
				}
				for _, target := range []Target{{}, {Env: "env0000"}, {Env: "env0002"}, {Env: "unknown"}, {Env: UnlistedEnv}, {Device: "device0000"}, {Role: "reader"}, {Env: "env0000", Device: "device0000"}} {
					for _, action := range []Action{EnvRead, EnvWrite, PolicyChange, MemberApprove, RoleAssign} {
						old, next := d.Holders(action, target), e.Holders(action, target)
						wantRemoved, wantAdded := false, false
						for _, id := range old {
							wantRemoved = wantRemoved || !slices.Contains(next, id)
						}
						for _, id := range next {
							wantAdded = wantAdded || !slices.Contains(old, id)
						}
						gotRemoved, gotAdded := d.HolderChanges(e, action, target)
						if gotRemoved != wantRemoved || gotAdded != wantAdded {
							t.Fatalf("action %v target %+v n %d m %d shift %v: %v/%v != %v/%v", action, target, n, m, shift, gotRemoved, gotAdded, wantRemoved, wantAdded)
						}
					}
				}
			}
		}
	}
}

var holdersRemoved, holdersAdded bool

func BenchmarkHolderChanges(b *testing.B) {
	for _, n := range []int{1000, 4096} {
		d := fixtureHolderDecision(n, 3)
		for _, m := range []int{n, n - 1, n + 1} {
			e := fixtureHolderDecision(m, 3)
			target := Target{Env: "env0000"}
			b.Run(fmt.Sprintf("stream/%d/%d", n, m), func(b *testing.B) {
				b.ReportAllocs()
				for b.Loop() {
					holdersRemoved, holdersAdded = d.HolderChanges(e, EnvRead, target)
				}
			})
			b.Run(fmt.Sprintf("lists/%d/%d", n, m), func(b *testing.B) {
				b.ReportAllocs()
				for b.Loop() {
					holdersRemoved = !slices.Equal(d.Holders(EnvRead, target), e.Holders(EnvRead, target))
				}
			})
		}
	}
}
