package app

import (
	"context"
	"testing"

	"github.com/enbu-net/enbu/pkg/config"
	"github.com/enbu-net/enbu/pkg/signing"
	"github.com/enbu-net/enbu/pkg/storage"
	"github.com/enbu-net/enbu/pkg/storage/storagetest"
)

// raceOnControl runs other while the first Control publish of a is in
// flight: after a looked at the environments, before the Control lands.
func raceOnControl(a *App, other func()) {
	done := false
	a.Storage = storagetest.Wrap(a.Storage, storagetest.Hooks{
		Publish: func(ctx context.Context, next storage.Store, o storage.Object) error {
			if o.Kind == storage.KindControl && !done {
				done = true
				other()
			}
			return next.Publish(ctx, o)
		},
	})
}

// A write that lands while its author loses the right to write, after the
// admin looked at the heads, is set aside by every reader. It must stay set
// aside when the author may write again: readers dropped it long ago, and
// bringing it back would undo whatever they did since.
func TestWriteSetAsideByARevocationStaysAsideAfterRegrant(t *testing.T) {
	t.Parallel()
	alice, bob := sharedWorkspace(t)
	if err := alice.EditSecret(bg, "default", "KEY", "before"); err != nil {
		t.Fatal(err)
	}
	if got := listOK(t, bob); got["KEY"] != "before" {
		t.Fatalf("bob reads %v", got)
	}
	bobID := mustMember(t, alice, bob).DeviceID
	raceOnControl(alice, func() {
		if err := bob.EditSecret(bg, "default", "KEY", "raced the revocation"); err != nil {
			t.Error(err)
		}
	})
	if err := alice.SetRole(bg, bobID, memberRole, "", false); err != nil {
		t.Fatal(err)
	}
	if got := listOK(t, alice); got["KEY"] != "before" {
		t.Fatalf("after the revocation alice reads %v", got)
	}
	if err := alice.AddSecret(bg, "default", "LATER", "x"); err != nil {
		t.Fatal(err)
	}
	if err := alice.SetRole(bg, bobID, memberRole, "", true); err != nil {
		t.Fatal(err)
	}
	for name, who := range map[string]*App{"alice": alice, "bob": bob} {
		if got := listOK(t, who); got["KEY"] != "before" || got["LATER"] != "x" {
			t.Fatalf("after giving the role back %s reads %v", name, got)
		}
	}
}

// Two admins change roles at once and fork the Control. The admin whose
// change landed second published it, and joins the fork itself, so its
// change took effect: it must not be reported as failed.
func TestConcurrentRoleChangesOfTwoAdminsBothSucceed(t *testing.T) {
	t.Parallel()
	alice := newAlice(t)
	carol := approved(t, alice)
	bob := approved(t, alice)
	if err := alice.SetRole(bg, mustMember(t, alice, carol).DeviceID, "admin", "", true); err != nil {
		t.Fatal(err)
	}
	bobID := mustMember(t, alice, bob).DeviceID
	raceOnControl(alice, func() {
		if err := carol.SetRole(bg, bobID, memberRole, "", false); err != nil {
			t.Error(err)
		}
	})
	if err := alice.SetRole(bg, bobID, adminRole, "", true); err != nil {
		t.Fatalf("the second of two concurrent role changes: %v", err)
	}
	for name, who := range map[string]*App{"alice": alice, "carol": carol} {
		members, err := who.ListMembers(bg)
		if err != nil {
			t.Fatal(err)
		}
		var roles []RoleBinding
		for _, m := range members {
			if m.DeviceID == bobID {
				roles = m.Roles
			}
		}
		if len(roles) != 1 || roles[0].Role != adminRole {
			t.Fatalf("%s sees bob with %+v, want only admin", name, roles)
		}
	}
}

// A session that reloads the Control answers mayWriteSince against the new
// head, not from what it found under the old one.
func TestMayWriteSinceFollowsAReloadedControl(t *testing.T) {
	t.Parallel()
	alice, bob := sharedWorkspace(t)
	bobID := mustMember(t, alice, bob).DeviceID
	s, err := alice.openSession(bg)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	named := s.head.Digest
	if !s.mayWriteSince(named, signing.DeviceID(bobID), config.ResourcePrefix+config.DefaultEnvironment) {
		t.Fatal("bob may not write before the revocation")
	}
	if err := alice.SetRole(bg, bobID, memberRole, "", false); err != nil {
		t.Fatal(err)
	}
	if err := alice.verifyControl(bg, s); err != nil {
		t.Fatal(err)
	}
	if s.mayWriteSince(named, signing.DeviceID(bobID), config.ResourcePrefix+config.DefaultEnvironment) {
		t.Fatal("after the reload bob still may write since the Control before his revocation")
	}
}

// A viewer that accepted a head keeps it in the moment between the Control
// that takes its author's right to write and the takeover of the head: a
// reader that never wrote takes nothing over, so it has nothing to lose.
func TestAViewerKeepsAnAcceptedHeadBeforeItsTakeover(t *testing.T) {
	t.Parallel()
	alice, bob, _ := restrictedDev(t)
	carol := approved(t, alice)
	bobID := mustMember(t, alice, bob).DeviceID
	carolID := mustMember(t, alice, carol).DeviceID
	if err := alice.SetRole(bg, bobID, "editor", "dev", true); err != nil {
		t.Fatal(err)
	}
	if err := alice.SetRole(bg, carolID, "viewer", "dev", true); err != nil {
		t.Fatal(err)
	}
	if err := bob.EditSecret(bg, "dev", "K", "bob"); err != nil {
		t.Fatal(err)
	}
	if got, err := carol.ListSecrets(bg, "dev"); err != nil || got["K"] != "bob" {
		t.Fatalf("carol reads %v, %v", got, err)
	}
	read := false
	alice.Storage = storagetest.Wrap(alice.Storage, storagetest.Hooks{
		Publish: func(ctx context.Context, next storage.Store, o storage.Object) error {
			if o.Kind == storage.KindState && !read {
				read = true
				if got, err := carol.ListSecrets(bg, "dev"); err != nil || got["K"] != "bob" {
					t.Errorf("before the takeover carol reads %v, %v", got, err)
				}
			}
			return next.Publish(ctx, o)
		},
	})
	if err := alice.SetRole(bg, bobID, "editor", "dev", false); err != nil {
		t.Fatal(err)
	}
	if !read {
		t.Fatal("the revocation took nothing over")
	}
}
