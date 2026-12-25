package repository

import (
	"fmt"
	"math/rand/v2"
	"slices"
	"testing"

	"github.com/enbu-net/enbu/pkg/policy"
)

func writerRemovedReference(old, next []string) bool {
	return slices.ContainsFunc(old, func(id string) bool { return !slices.Contains(next, id) })
}

// holderDecision builds canonical device grants from the test's (possibly
// duplicated) device list. Real decisions guarantee unique grants.
func holderDecision(ids []string) *policy.Decision {
	d := &policy.Decision{}
	for _, id := range slices.Compact(slices.Clone(ids)) {
		d.Grants = append(d.Grants, policy.Grant{Device: id, Action: policy.PolicyChange})
	}
	return d
}

func TestWriterRemovedMatchesListMembership(t *testing.T) {
	t.Parallel()
	r := rand.New(rand.NewPCG(7, 31))
	for range 1000 {
		var old, next []string
		for range 128 {
			id := fmt.Sprintf("%04d", r.Uint32N(40))
			switch r.Uint32N(3) {
			case 0:
				old = append(old, id)
			case 1:
				next = append(next, id)
			case 2:
				old = append(old, id)
				next = append(next, id)
			}
		}
		slices.Sort(old)
		slices.Sort(next)
		for _, pair := range [][2][]string{{old, next}, {next, old}, {old, old}, {nil, old}, {old, nil}} {
			got, _ := holderDecision(pair[0]).HolderChanges(holderDecision(pair[1]), policy.PolicyChange, policy.Target{})
			if want := writerRemovedReference(pair[0], pair[1]); got != want {
				t.Fatalf("membership mismatch: %v != %v", got, want)
			}
		}
	}
}

var writerRemovedBenchSink bool

func BenchmarkWriterRemoved(b *testing.B) {
	for _, n := range []int{1000, 4096} {
		old := make([]string, n)
		for i := range old {
			old[i] = fmt.Sprintf("%04d", i)
		}
		next := slices.Clone(old)
		d, e := holderDecision(old), holderDecision(next)
		b.Run(fmt.Sprintf("%d/linear", n), func(b *testing.B) {
			for b.Loop() {
				writerRemovedBenchSink, _ = d.HolderChanges(e, policy.PolicyChange, policy.Target{})
			}
		})
		b.Run(fmt.Sprintf("%d/list", n), func(b *testing.B) {
			for b.Loop() {
				writerRemovedBenchSink = writerRemovedReference(old, next)
			}
		})
	}
}
