package app

import (
	"testing"

	"github.com/enbu-net/enbu/pkg/apperr"
)

// A conflict an environment holds does not stop a member change: only its
// key is replaced, and the resolution is sealed with that key.
func TestRemovingAMemberDuringAConflictReplacesOnlyTheKey(t *testing.T) {
	t.Parallel()
	alice, bob := sharedWorkspace(t)
	carol := approved(t, alice)
	if err := alice.AddVariable(bg, Env("default"), "", "K", "base"); err != nil {
		t.Fatal(err)
	}
	raceOnPublish(alice, func() {
		if err := bob.EditVariable(bg, Env("default"), "", "K", "bob"); err != nil {
			t.Error(err)
		}
	})
	if err := alice.EditVariable(bg, Env("default"), "", "K", "alice"); err != nil {
		t.Fatal(err)
	}
	if err := alice.RemoveMember(bg, mustMember(t, alice, carol).DeviceID); err != nil {
		t.Fatalf("removal during a conflict = %v", err)
	}
	set, err := alice.ListConflicts(bg, "default")
	if err != nil || set == nil || len(set.Conflicts) != 1 {
		t.Fatalf("conflicts = %+v, %v", set, err)
	}
	s, err := alice.openSession(bg)
	if err != nil {
		t.Fatal(err)
	}
	current, err := s.keysCurrent(bg, s.resource("default"))
	s.Close()
	if err != nil || !current {
		t.Fatalf("key after the removal current = %v, %v", current, err)
	}
	if _, err := carol.ListVariables(bg, "default", ""); !apperr.Is(err, apperr.CodeNotMember) {
		t.Fatalf("removed device read = %v", err)
	}
}
