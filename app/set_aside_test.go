package app

import (
	"testing"

	"github.com/opencontainers/go-digest"
)

// A write that raced the revocation of its author's role is set aside on
// every device; status names it, who wrote it and whose change set it
// aside, so nobody loses it silently, and the admin can review it.
func TestStatusNamesARevisionAChangeSetAside(t *testing.T) {
	t.Parallel()
	alice, bob, dev := restrictedDev(t)
	bobID := mustMember(t, alice, bob).DeviceID
	if err := alice.SetRole(bg, bobID, "editor", "dev", true); err != nil {
		t.Fatal(err)
	}
	if err := bob.EditVariable(bg, Env("dev"), "", "K", "bob"); err != nil {
		t.Fatal(err)
	}
	if status, err := alice.FileStatus(bg, "dev"); err != nil || len(status.SetAside) != 0 {
		t.Fatalf("before the revocation: %+v, %v", status, err)
	}
	raceOnControl(alice, func() {
		if err := bob.EditVariable(bg, Env("dev"), "", "K", "raced the revocation"); err != nil {
			t.Error(err)
		}
	})
	err := alice.SetRole(bg, bobID, "editor", "dev", false)
	t.Logf("revocation: %v", err)
	if got, err := alice.ListVariables(bg, "dev", ""); err != nil || got["K"] != "bob" {
		t.Fatalf("alice reads %v, %v", got, err)
	}
	status, err := alice.FileStatus(bg, "dev")
	if err != nil {
		t.Fatal(err)
	}
	if len(status.SetAside) != 1 {
		t.Fatalf("set aside: %+v", status.SetAside)
	}
	r := status.SetAside[0]
	s, err := alice.openSession(bg)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	sv, err := s.loadResource(bg, dev)
	if err != nil {
		t.Fatal(err)
	}
	head := viewState(sv, digest.Digest(r.Revision))
	if head == nil || string(head.Author) != bobID || r.Author == "" || r.By == "" || r.Author == r.By || r.Timestamp.IsZero() {
		t.Fatalf("set aside %+v", r)
	}
	if _, err := alice.ReviewRemovedRevision(bg, "dev", r.Revision, ""); err != nil {
		t.Fatalf("the admin cannot review what status names: %v", err)
	}
}
