package app

import (
	"testing"

	"github.com/enbu-net/enbu/pkg/apperr"
	"github.com/enbu-net/enbu/pkg/signing"
	"github.com/enbu-net/enbu/pkg/wsp"
)

// makeAdmin approves a device and gives it the admin role.
func makeAdmin(t *testing.T, alice *App) (*App, string) {
	t.Helper()
	dev := approved(t, alice)
	id := mustMember(t, alice, dev).DeviceID
	if err := alice.SetRole(bg, id, "admin", "", true); err != nil {
		t.Fatal(err)
	}
	return dev, id
}

// staleRemoval has dev, working from the Control it opened before, remove
// victim; that forks the Control.
func staleRemoval(t *testing.T, s *session, victim string) {
	t.Helper()
	if _, err := wsp.UpdateControl(bg, s.store, s.view, s.signer, func(c *wsp.Control) error {
		c.RemovePrincipal(signing.DeviceID(victim))
		return nil
	}); !apperr.Is(wspError(err), apperr.CodeControlForked) {
		t.Fatalf("the late removal must fork the Control: %v", err)
	}
}

// A removed admin that forks from the Control before its removal to remove
// its remover is indistinguishable from a concurrent mutual removal, and the
// plain merge would take both out. carol accepted the removal first, so her
// device keeps that branch when it joins the fork.
func TestLateForkOfARemovedAdminKeepsTheBranchAcceptedFirst(t *testing.T) {
	t.Parallel()
	alice := newAlice(t)
	aliceID := mustMember(t, alice, alice).DeviceID
	bob, bobID := makeAdmin(t, alice)
	carol, _ := makeAdmin(t, alice)

	bs, err := bob.openSession(bg)
	if err != nil {
		t.Fatal(err)
	}
	defer bs.Close()
	if err := alice.RemoveMember(bg, bobID); err != nil {
		t.Fatal(err)
	}
	if _, err := carol.ListMembers(bg); err != nil { // carol accepts the removal
		t.Fatal(err)
	}
	staleRemoval(t, bs, aliceID)

	members, err := carol.ListMembers(bg) // and joins the fork
	if err != nil {
		t.Fatal(err)
	}
	listed := map[string]bool{}
	for _, m := range members {
		listed[m.DeviceID] = true
	}
	if !listed[aliceID] || listed[bobID] {
		t.Fatalf("members after the join = %v; alice must stay and bob stay out", listed)
	}
	if _, err := alice.ListMembers(bg); err != nil {
		t.Fatalf("alice after the join: %v", err)
	}
}

// When the only two admins remove each other, nobody may join the heads:
// every device stops with control_unjoinable, which tells them to found the
// workspace again, instead of waiting for an admin that cannot come.
func TestMutualRemovalOfTheOnlyAdminsIsUnjoinable(t *testing.T) {
	t.Parallel()
	alice := newAlice(t)
	aliceID := mustMember(t, alice, alice).DeviceID
	bob, bobID := makeAdmin(t, alice)
	eve := approved(t, alice)

	bs, err := bob.openSession(bg)
	if err != nil {
		t.Fatal(err)
	}
	defer bs.Close()
	if err := alice.RemoveMember(bg, bobID); err != nil {
		t.Fatal(err)
	}
	staleRemoval(t, bs, aliceID)
	for name, dev := range map[string]*App{"alice": alice, "bob": bob, "eve": eve} {
		if _, err := dev.ListMembers(bg); !apperr.Is(err, apperr.CodeControlUnjoinable) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if _, err := eve.InitializeRepository(bg, InitOptions{}); !apperr.Is(err, apperr.CodeControlUnjoinable) {
		t.Errorf("init: %v", err)
	}
}
