package app

import (
	"bytes"
	"context"
	"testing"

	"github.com/enbu-net/enbu/pkg/apperr"
	"github.com/enbu-net/enbu/pkg/environment"
	"github.com/enbu-net/enbu/pkg/policy"
	"github.com/enbu-net/enbu/pkg/signing"
	"github.com/enbu-net/enbu/pkg/storage"
	"github.com/enbu-net/enbu/pkg/storage/storagetest"
	"github.com/enbu-net/enbu/pkg/wsp"
	"github.com/opencontainers/go-digest"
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
	if err := alice.EditVariable(bg, Env("default"), "", "KEY", "before"); err != nil {
		t.Fatal(err)
	}
	if got := listOK(t, bob); got["KEY"] != "before" {
		t.Fatalf("bob reads %v", got)
	}
	bobID := mustMember(t, alice, bob).DeviceID
	raceOnControl(alice, func() {
		if err := bob.EditVariable(bg, Env("default"), "", "KEY", "raced the revocation"); err != nil {
			t.Error(err)
		}
	})
	if err := alice.SetRole(bg, bobID, memberRole, "", false); err != nil {
		t.Fatal(err)
	}
	if got := listOK(t, alice); got["KEY"] != "before" {
		t.Fatalf("after the revocation alice reads %v", got)
	}
	if err := alice.AddVariable(bg, Env("default"), "", "LATER", "x"); err != nil {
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
	if may, err := s.mayWriteSince(named, signing.DeviceID(bobID), environment.ResourcePrefix+environment.DefaultName); err != nil || !may {
		t.Fatal("bob may not write before the revocation")
	}
	if err := alice.SetRole(bg, bobID, memberRole, "", false); err != nil {
		t.Fatal(err)
	}
	if err := alice.verifyControl(bg, s); err != nil {
		t.Fatal(err)
	}
	if may, err := s.mayWriteSince(named, signing.DeviceID(bobID), environment.ResourcePrefix+environment.DefaultName); err != nil || may {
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
	if err := bob.EditVariable(bg, Env("dev"), "", "K", "bob"); err != nil {
		t.Fatal(err)
	}
	if got, err := carol.ListVariables(bg, "dev", ""); err != nil || got["K"] != "bob" {
		t.Fatalf("carol reads %v, %v", got, err)
	}
	read := false
	alice.Storage = storagetest.Wrap(alice.Storage, storagetest.Hooks{
		Publish: func(ctx context.Context, next storage.Store, o storage.Object) error {
			if o.Kind == storage.KindState && !read {
				read = true
				if got, err := carol.ListVariables(bg, "dev", ""); err != nil || got["K"] != "bob" {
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

// A write that lands after the admin listed the heads its revocation vouches
// for is set aside by every reader, a viewer that accepted it meanwhile
// included: what a device had seen decides nothing.
func TestAViewerDropsARacedWriteTheRevocationDidNotVouchFor(t *testing.T) {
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
	if err := bob.EditVariable(bg, Env("dev"), "", "K", "vouched"); err != nil {
		t.Fatal(err)
	}
	raceOnControl(alice, func() {
		if err := bob.EditVariable(bg, Env("dev"), "", "K", "raced"); err != nil {
			t.Error(err)
		}
		if got, err := carol.ListVariables(bg, "dev", ""); err != nil || got["K"] != "raced" {
			t.Errorf("before the revocation carol reads %v, %v", got, err)
		}
	})
	if err := alice.SetRole(bg, bobID, "editor", "dev", false); err != nil {
		t.Fatal(err)
	}
	for name, d := range map[string]*App{"alice": alice, "carol": carol} {
		if got, err := d.ListVariables(bg, "dev", ""); err != nil || got["K"] != "vouched" {
			t.Fatalf("after the revocation %s reads %v, %v", name, got, err)
		}
	}
}

// A compaction's floor stands for the history it removed: a Control that
// takes its author's right away without vouching for it (a write that landed
// after the admin listed the heads) must not leave the environment with no
// revision anyone trusts.
func TestACompactionFloorOutlivesItsAuthorsRight(t *testing.T) {
	t.Parallel()
	alice, bob := sharedWorkspace(t)
	if err := alice.EditVariable(bg, Env("default"), "", "KEY", "alice"); err != nil {
		t.Fatal(err)
	}
	if err := bob.EditVariable(bg, Env("default"), "", "KEY", "bob"); err != nil {
		t.Fatal(err)
	}
	if _, err := alice.CompactHistory(bg, "default", 1); err != nil {
		t.Fatal(err)
	}
	bobID := signing.DeviceID(mustMember(t, alice, bob).DeviceID)
	changeControl(t, alice, func(c *wsp.Control) {
		c.SetBinding(wsp.Binding{Device: bobID, Role: memberRole}, false)
	})
	if got := listOK(t, alice); got["KEY"] != "bob" {
		t.Fatalf("after the revocation alice reads %v", got)
	}
}

// A write whose author loses the right to write while it is stored is
// reported as it ends for every reader: saved when the change vouched for it,
// refused when the change set it aside.
func TestAWriteRacingItsRevocationReportsWhatReadersSee(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name             string
		vouched, builtOn bool
	}{{"set-aside", false, false}, {"vouched", true, false}, {"built-on", true, true}} {
		vouched := c.vouched
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()

			alice, bob := sharedWorkspace(t)
			if err := alice.EditVariable(bg, Env("default"), "", "KEY", "before"); err != nil {
				t.Fatal(err)
			}
			bobID := mustMember(t, alice, bob).DeviceID
			done := false
			bob.Storage = storagetest.Wrap(bob.Storage, storagetest.Hooks{
				Publish: func(ctx context.Context, next storage.Store, o storage.Object) error {
					if o.Kind != storage.KindState || done {
						return next.Publish(ctx, o)
					}
					done = true
					revoke := func() {
						if err := alice.SetRole(bg, bobID, memberRole, "", false); err != nil {
							t.Error(err)
						}
					}
					if !vouched {
						revoke() // before the revision is stored: alice cannot list it
						return next.Publish(ctx, o)
					}
					err := next.Publish(ctx, o)
					if c.builtOn {
						// Alice writes on top of bob's revision, so it is no
						// head when she revokes bob: her head keeps it.
						if err := alice.AddVariable(bg, Env("default"), "", "OTHER", "alice"); err != nil {
							t.Error(err)
						}
					}
					revoke()
					return err
				},
			})
			err := bob.EditVariable(bg, Env("default"), "", "KEY", "bob")
			want := "before"
			if vouched {
				want = "bob"
				if err != nil {
					t.Fatalf("a write the revocation vouched for: %v", err)
				}
			} else if !apperr.Is(err, apperr.CodeAccessDenied) {
				t.Fatalf("a write the revocation set aside: %v, want access_denied", err)
			}
			if got := listOK(t, alice); got["KEY"] != want {
				t.Fatalf("alice reads %v, want KEY=%s", got, want)
			}
		})
	}
}

// A vouch survives a fork: the revoking Control stays in the history of the
// resolution, which carries no takeovers of its own, so the head it vouched
// for is still kept once the fork is joined.
func TestAVouchSurvivesAForkedControl(t *testing.T) {
	t.Parallel()
	alice, bob, _ := restrictedDev(t)
	carol := approved(t, alice)
	dave := approved(t, alice)
	bobID := mustMember(t, alice, bob).DeviceID
	carolID := mustMember(t, alice, carol).DeviceID
	daveID := mustMember(t, alice, dave).DeviceID
	for _, r := range []struct{ id, role, env string }{{bobID, "editor", "dev"}, {carolID, "admin", ""}, {carolID, "viewer", "dev"}} {
		if err := alice.SetRole(bg, r.id, r.role, r.env, true); err != nil {
			t.Fatal(err)
		}
	}
	if err := alice.EditVariable(bg, Env("dev"), "", "K", "alice"); err != nil {
		t.Fatal(err)
	}
	if err := bob.EditVariable(bg, Env("dev"), "", "K", "bob"); err != nil {
		t.Fatal(err)
	}
	if got, err := carol.ListVariables(bg, "dev", ""); err != nil || got["K"] != "bob" {
		t.Fatalf("carol reads %v, %v", got, err)
	}
	// Carol, who may not write dev, revokes bob while alice changes
	// another role: the Control forks, and alice's next operation joins it.
	raceOnControl(carol, func() {
		if err := alice.SetRole(bg, daveID, "viewer", "dev", true); err != nil {
			t.Error(err)
		}
	})
	if err := carol.SetRole(bg, bobID, "editor", "dev", false); err != nil {
		t.Fatal(err)
	}
	for name, d := range map[string]*App{"alice": alice, "carol": carol, "dave": dave} {
		if got, err := d.ListVariables(bg, "dev", ""); err != nil || got["K"] != "bob" {
			t.Fatalf("after the fork %s reads %v, %v", name, got, err)
		}
	}
}

// A write that raced one removal stays set aside when its author, readmitted
// later, is removed again: the second removal has nothing new to review.
func TestASecondRemovalIgnoresAWriteTheFirstSetAside(t *testing.T) {
	t.Parallel()
	alice, bob := sharedWorkspace(t)
	if err := alice.EditVariable(bg, Env("default"), "", "KEY", "before"); err != nil {
		t.Fatal(err)
	}
	if got := listOK(t, bob); got["KEY"] != "before" {
		t.Fatalf("bob reads %v", got)
	}
	bobID := mustMember(t, alice, bob).DeviceID
	raceOnControl(alice, func() {
		if err := bob.EditVariable(bg, Env("default"), "", "KEY", "raced the removal"); err != nil {
			t.Error(err)
		}
	})
	if err := alice.RemoveMember(bg, bobID); !apperr.Is(err, apperr.CodeRemovalWriteRace) {
		t.Fatalf("first removal: %v", err)
	}
	if err := alice.RemoveMember(bg, bobID); err != nil {
		t.Fatalf("finishing the first removal: %v", err)
	}
	if _, err := bob.InitializeRepository(bg, InitOptions{}); err != nil {
		t.Fatal(err)
	}
	if err := alice.ApproveMember(bg, bobID, ""); err != nil {
		t.Fatal(err)
	}
	if err := alice.RemoveMember(bg, bobID); err != nil {
		t.Fatalf("second removal: %v", err)
	}
	if got := listOK(t, alice); got["KEY"] != "before" {
		t.Fatalf("alice reads %v", got)
	}
}

// A removal vouches for a head of an environment this device accepted even
// when the environment is deleted, unregistered, and past the scope budget:
// otherwise readers fall back to the head before the deletion and the
// environment comes back.
func TestARemovalVouchesForADeletionPastTheScanBudget(t *testing.T) {
	t.Parallel()
	alice, bob := sharedWorkspace(t)
	if err := bob.CreateEnvironment(bg, "gone"); err != nil {
		t.Fatal(err)
	}
	if err := bob.AddVariable(bg, Env("gone"), "", "K", "v"); err != nil {
		t.Fatal(err)
	}
	if err := alice.EditVariable(bg, Env("gone"), "", "K", "alice"); err != nil {
		t.Fatal(err)
	}
	if got, err := bob.ListVariables(bg, "gone", ""); err != nil || got["K"] != "alice" {
		t.Fatalf("bob reads %v, %v", got, err)
	}
	if err := bob.SwitchEnvironment(bg, "default"); err != nil {
		t.Fatal(err)
	}
	if _, err := bob.DeleteEnvironment(bg, "gone", false); err != nil {
		t.Fatal(err)
	}
	alice.Limits.ExaminedScopes = -1
	if err := alice.RemoveMember(bg, mustMember(t, alice, bob).DeviceID); err != nil {
		t.Fatal(err)
	}
	envs, err := alice.ListEnvironments(bg)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range envs {
		if e.Name == "gone" {
			t.Fatalf("the deleted environment came back: %+v", envs)
		}
	}
}

// A member who lost the right to write an environment may still change the
// Control in other ways, and a Control lists whatever takeovers its author
// likes. A revision of theirs that the revocation set aside must stay aside
// when they list it themselves: only the Control that took the right away
// vouches for a head.
func TestAListedTakeoverCountsOnlyFromTheControlThatTookTheRight(t *testing.T) {
	t.Parallel()
	alice, bob, dev := restrictedDev(t)
	bobID := mustMember(t, alice, bob).DeviceID
	if err := alice.SetRole(bg, bobID, "editor", "dev", true); err != nil {
		t.Fatal(err)
	}
	if err := bob.EditVariable(bg, Env("dev"), "", "K", "bob"); err != nil {
		t.Fatal(err)
	}
	raceOnControl(alice, func() {
		if err := bob.EditVariable(bg, Env("dev"), "", "K", "raced the revocation"); err != nil {
			t.Error(err)
		}
	})
	if err := alice.SetRole(bg, bobID, "editor", "dev", false); err != nil {
		t.Fatal(err)
	}
	s, err := bob.openSession(bg)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	sv, err := s.loadResource(bg, dev)
	if err != nil {
		t.Fatal(err)
	}
	var late []digest.Digest
	for _, h := range sv.Heads {
		if string(h.Author) == bobID {
			late = append(late, h.Digest)
		}
	}
	if len(late) != 1 {
		t.Fatalf("bob's raced revision is not a head: %d heads of his", len(late))
	}
	if _, err := wsp.UpdateControl(bg, s.store, s.view, s.signer, func(c *wsp.Control) error {
		c.Envs = append(c.Envs, wsp.Env{Resource: environment.ResourcePrefix + "another"})
		c.Takeovers = []wsp.TakeoverSet{{Resource: dev, Heads: late}}
		return nil
	}); err != nil {
		t.Fatalf("bob's Control change: %v", err)
	}
	if got, err := alice.ListVariables(bg, "dev", ""); err != nil || got["K"] != "bob" {
		t.Fatalf("after bob listed his own revision alice reads %v, %v", got, err)
	}
}

// Two concurrent Control changes each take the right to write from the author
// of one revision: an admin who sees dave's head over bob's removes bob while
// another, who saw only bob's, revokes dave. Dave's head is set aside, since
// the revocation did not vouch for it, and bob's revision beneath it stands
// in: the removal must have vouched for it too, or what bob wrote, which
// every device had read, would be lost.
func TestARemovalVouchesForTheRevisionBeneathAHeadAnotherChangeSetsAside(t *testing.T) {
	t.Parallel()
	alice := newAlice(t)
	carol := approved(t, alice)
	bob := approved(t, alice)
	dave := approved(t, alice)
	if err := alice.SetRole(bg, mustMember(t, alice, carol).DeviceID, adminRole, "", true); err != nil {
		t.Fatal(err)
	}
	bobID := mustMember(t, alice, bob).DeviceID
	daveID := mustMember(t, alice, dave).DeviceID
	if err := bob.EditVariable(bg, Env("default"), "", "KEY", "bob"); err != nil {
		t.Fatal(err)
	}
	if got := listOK(t, carol); got["KEY"] != "bob" {
		t.Fatalf("carol reads %v", got)
	}
	raceOnControl(carol, func() {
		if err := dave.AddVariable(bg, Env("default"), "", "OTHER", "dave"); err != nil {
			t.Error(err)
		}
		if err := alice.RemoveMember(bg, bobID); err != nil {
			t.Error(err)
		}
	})
	if err := carol.SetRole(bg, daveID, memberRole, "", false); err != nil {
		t.Fatal(err)
	}
	for name, who := range map[string]*App{"alice": alice, "carol": carol} {
		if got := listOK(t, who); got["KEY"] != "bob" || got["OTHER"] != "" {
			t.Fatalf("after both changes %s reads %v", name, got)
		}
	}
}

// One change takes the right to write from two writers whose revisions sit
// one on the other, while another admin, who saw only the lower one, takes
// it from the upper writer alone. The upper revision is set aside, as the
// second change did not vouch for it; the lower one stands in, vouched for by
// the first change through the revision it listed above it. The first admin
// cannot read the environment, so no rewrite of its own takes the revisions
// over.
func TestATakeoverVouchesForTheHistoryBeneathTheRevisionItLists(t *testing.T) {
	t.Parallel()
	alice, bob, _ := restrictedDev(t)
	carol := approved(t, alice)
	dave := approved(t, alice)
	erin := approved(t, alice)
	bobID := mustMember(t, alice, bob).DeviceID
	carolID := mustMember(t, alice, carol).DeviceID
	daveID := mustMember(t, alice, dave).DeviceID
	erinID := mustMember(t, alice, erin).DeviceID
	for _, r := range []struct{ id, role, env string }{
		{bobID, "editor", "dev"}, {daveID, "editor", "dev"}, {carolID, adminRole, ""}, {carolID, "viewer", "dev"}, {erinID, adminRole, ""},
	} {
		if err := alice.SetRole(bg, r.id, r.role, r.env, true); err != nil {
			t.Fatal(err)
		}
	}
	if err := bob.EditVariable(bg, Env("dev"), "", "K", "bob"); err != nil {
		t.Fatal(err)
	}
	if got, err := carol.ListVariables(bg, "dev", ""); err != nil || got["K"] != "bob" {
		t.Fatalf("carol reads %v, %v", got, err)
	}
	adminEditors := bytes.Replace(policy.DefaultSource(),
		[]byte(`writers(env) := env_role("editor", env.id) if restricted(env)`),
		[]byte(`writers(env) := env_role("editor", env.id) & admins if restricted(env)`), 1)
	if bytes.Equal(adminEditors, policy.DefaultSource()) {
		t.Fatal("the default policy changed; update the test")
	}
	raceOnControl(carol, func() {
		if err := dave.AddVariable(bg, Env("dev"), "", "OTHER", "dave"); err != nil {
			t.Error(err)
		}
		if _, err := erin.SetPolicy(bg, adminEditors); err != nil {
			t.Error(err)
		}
	})
	if err := carol.SetRole(bg, daveID, "editor", "dev", false); err != nil {
		t.Fatal(err)
	}
	for name, who := range map[string]*App{"alice": alice, "carol": carol} {
		if got, err := who.ListVariables(bg, "dev", ""); err != nil || got["K"] != "bob" || got["OTHER"] != "" {
			t.Fatalf("after both changes %s reads %v, %v", name, got, err)
		}
	}
}
