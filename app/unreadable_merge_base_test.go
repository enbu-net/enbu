package app

import (
	"reflect"
	"testing"
)

// A device approved later reads the history through the key chain, so it
// merges a branch from before its approval against the real base instead of
// treating every difference as a conflict.
func TestNewMemberMergesWithHistoricalKey(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, value string
		deleted     bool
	}{{"same", "v1", false}, {"edit", "restored", false}, {"empty", "", false}, {"delete", "", true}} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			alice := newAlice(t)
			s, err := alice.openSession(bg)
			if err != nil {
				t.Fatal(err)
			}
			resource := s.resource("default")
			read, err := s.readResource(bg, resource, false)
			if err != nil {
				t.Fatal(err)
			}
			parents := read.parents()
			s.Close()
			bob := approved(t, alice)
			// Approval publishes v1 for Bob. A concurrent write branches
			// from the revision before the approval.
			s, err = alice.openSession(bg)
			if err != nil {
				t.Fatal(err)
			}
			want := map[string]string{}
			if !tc.deleted {
				want["KEY"] = tc.value
			}
			_, err = s.writeState(bg, resource, asEnvContent(want), parents)
			s.Close()
			if err != nil {
				t.Fatal(err)
			}
			got, err := bob.ListVariables(bg, "default", "")
			if err != nil || !reflect.DeepEqual(got, want) {
				t.Fatalf("merge against the pre-approval base: %v %v", got, err)
			}
		})
	}
}
