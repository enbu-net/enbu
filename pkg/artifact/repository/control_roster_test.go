package repository

import (
	"encoding/binary"
	"fmt"
	"reflect"
	"testing"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/policy"
)

func rosterFixture(n, roles int) *Control {
	c := &Control{Members: make([]Principal, 0, n), Bindings: make([]Binding, 0, n*roles)}
	for i := range n {
		var id artifact.Digest
		binary.BigEndian.PutUint64(id[:], uint64(i))
		c.Members = append(c.Members, Principal{Device: id})
		for j := range roles {
			c.Bindings = append(c.Bindings, Binding{Device: id, Role: fmt.Sprintf("role%04d", j)})
		}
	}
	return c
}

func TestRosterBindingIDs(t *testing.T) {
	t.Parallel()
	c := rosterFixture(10, 3)
	// Bind only a subset; also exercise an unknown and out-of-order ID.
	c.Bindings = append(c.Bindings[3:6:6], c.Bindings[18:24]...)
	c.Bindings = append(c.Bindings, Binding{Device: artifact.Digest{0xff}, Role: "unknown"}, Binding{Device: c.Members[0].Device, Role: "first"})
	scope := artifact.ID{0xF0}
	c.Bindings[0].Scope = &scope
	got := c.roster()
	want := make([]policy.Binding, 0, len(c.Bindings))
	for _, b := range c.Bindings {
		want = append(want, policy.Binding{Device: deviceName(b.Device), Role: b.Role, Env: bindingScope(b)})
	}
	if !reflect.DeepEqual(got.Bindings, want) {
		t.Fatal("binding IDs changed")
	}
	for i, d := range got.Devices {
		if d.ID != deviceName(c.Members[i].Device) || d.Name != d.ID {
			t.Fatal("device ID changed")
		}
	}
}

var rosterBenchmarkSink policy.Roster

func BenchmarkControlRoster(b *testing.B) {
	for _, size := range []struct{ n, roles int }{{1, 1}, {1000, 3}, {4096, 1}} {
		b.Run(fmt.Sprintf("%d/%d", size.n, size.roles), func(b *testing.B) {
			c := rosterFixture(size.n, size.roles)
			b.ReportAllocs()
			for b.Loop() {
				rosterBenchmarkSink = c.roster()
			}
		})
	}
}
