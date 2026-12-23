package repository

import (
	"fmt"
	"math/rand/v2"
	"slices"
	"testing"

	"github.com/enbu-net/enbu/pkg/artifact"
)

func plannedReadersReference(members []Principal, names []string) []Reader {
	readers := map[string]bool{}
	for _, name := range names {
		readers[name] = true
	}
	var out []Reader
	for _, p := range members {
		if readers[deviceName(p.Device)] {
			out = append(out, Reader{Device: p.Device, Recipient: p.Recipient})
		}
	}
	return out
}

func readerPlanFixture(n int, r *rand.Rand) ([]Principal, []string) {
	members := make([]Principal, n)
	var names []string
	for i := range members {
		for j := range members[i].Device {
			members[i].Device[j] = byte(r.Uint32())
		}
		members[i].Recipient = fmt.Sprintf("reader-%d", i)
		if r.IntN(2) == 0 {
			names = append(names, deviceName(members[i].Device))
		}
	}
	slices.SortFunc(members, func(a, b Principal) int { return artifact.CompareDigest(a.Device, b.Device) })
	slices.Sort(names)
	return members, names
}

func TestPlannedReadersMatchesMembershipMap(t *testing.T) {
	t.Parallel()
	r := rand.New(rand.NewPCG(17, 23))
	for n := range 128 {
		members, names := readerPlanFixture(n, r)
		_, absent := readerPlanFixture(n, r)
		all := make([]string, 0, len(members))
		for _, p := range members {
			all = append(all, deviceName(p.Device))
		}
		mixed := append(slices.Clone(names), absent...)
		for _, subset := range [][]string{nil, names, all, absent, mixed, {"", "invalid"}, append(slices.Clone(names), "invalid")} {
			slices.Sort(subset)
			got, want := plannedReaders(members, subset), plannedReadersReference(members, subset)
			if !slices.Equal(got, want) || (got == nil) != (want == nil) {
				t.Fatalf("reader plan differs for %d members", n)
			}
		}
	}
}

var plannedReadersSink []Reader

func BenchmarkPlannedReaders(b *testing.B) {
	for _, n := range []int{1000, 4096} {
		members, names := readerPlanFixture(n, rand.New(rand.NewPCG(17, 23)))
		b.Run(fmt.Sprintf("%d/stream", n), func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				plannedReadersSink = plannedReaders(members, names)
			}
		})
		b.Run(fmt.Sprintf("%d/map", n), func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				plannedReadersSink = plannedReadersReference(members, names)
			}
		})
	}
}
