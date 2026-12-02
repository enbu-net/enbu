package wsp

import (
	"fmt"
	"testing"

	"github.com/enbu-net/enbu/pkg/signing"
)

// BenchmarkRequiredActions measures the actions of one role change in a team
// of a thousand members with three roles each.
func BenchmarkRequiredActions(b *testing.B) {
	var parent Control
	for i := range 1000 {
		id := signing.DeviceID(fmt.Sprintf("device-%04d", i))
		parent.Principals = append(parent.Principals, Principal{ID: id})
		for _, role := range []string{"admin", "member", "viewer"} {
			parent.Bindings = append(parent.Bindings, Binding{Device: id, Role: role})
		}
	}
	child := parent
	child.Bindings = append(append([]Binding(nil), parent.Bindings[:1500]...), parent.Bindings[1501:]...)
	for b.Loop() {
		if got := requiredActions(&parent, &child); len(got) != 1 {
			b.Fatalf("got %v", got)
		}
	}
}
