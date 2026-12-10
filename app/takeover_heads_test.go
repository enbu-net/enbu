package app

import (
	"fmt"
	"slices"
	"testing"

	"github.com/enbu-net/enbu/pkg/signing"
	"github.com/enbu-net/enbu/pkg/wsp"
)

// A change that takes the right to write from every writer of a long history
// lists, per path down from a head, only the first revision whose author
// loses the right: the listing stays as wide as the heads, not as long as
// the history, so a Control taking many writers' right still fits.
func TestTakeoversStayAsWideAsTheHeads(t *testing.T) {
	t.Parallel()
	alice := newAlice(t)
	writers := []*App{approved(t, alice), approved(t, alice), approved(t, alice)}
	var ids []signing.DeviceID
	for i, w := range writers {
		ids = append(ids, signing.DeviceID(mustMember(t, alice, w).DeviceID))
		if err := w.AddVariable(bg, Env("default"), "", fmt.Sprintf("K%d", i), "v"); err != nil {
			t.Fatal(err)
		}
	}
	last := writers[len(writers)-1]
	s, err := last.openSession(bg)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	resource := s.resource("default")
	sv, err := s.loadResource(bg, resource)
	if err != nil {
		t.Fatal(err)
	}
	next := s.head.Control
	next.Bindings = slices.DeleteFunc(slices.Clone(next.Bindings), func(b wsp.Binding) bool { return slices.Contains(ids, b.Device) })
	heads, err := s.takeoverHeads(sv, &next, resource)
	if err != nil {
		t.Fatal(err)
	}
	if len(heads) != 1 || heads[0] != sv.Heads[0].Digest {
		t.Fatalf("takeovers %v, want only the head %v", heads, sv.Heads[0].Digest)
	}
}
