package app

import (
	"reflect"
	"testing"

	"github.com/enbu-net/enbu/app/apptest"

	"github.com/enbu-net/enbu/pkg/apperr"
	"github.com/enbu-net/enbu/pkg/policy"
	"github.com/enbu-net/enbu/pkg/signing"
	"github.com/enbu-net/enbu/pkg/wsp"
)

// Two admins who change the members at the same time fork the Control. A
// device that is not an admin of every head stops; the next ordinary operation
// of an admin of every head joins the fork with a 3-way merge, which keeps both
// approvals.
func TestControlForkIsJoinedByAnAdminsNextOperation(t *testing.T) {
	t.Parallel()
	alice := newAlice(t)
	bob := approved(t, alice)
	if err := alice.SetRole(bg, mustMember(t, alice, bob).DeviceID, "admin", "", true); err != nil {
		t.Fatal(err)
	}
	eve := approved(t, alice) // a plain member
	carol, dave := newDevice(t, alice), newDevice(t, alice)
	requestJoin(t, carol)
	requestJoin(t, dave)
	carolEntry, daveEntry := principalOf(t, carol), principalOf(t, dave)

	as, err := alice.openSession(bg)
	if err != nil {
		t.Fatal(err)
	}
	defer as.Close()
	bs, err := bob.openSession(bg)
	if err != nil {
		t.Fatal(err)
	}
	defer bs.Close()
	if _, err := wsp.UpdateControl(bg, as.store, as.view, as.signer, func(c *wsp.Control) error {
		admitEntry(c, carolEntry)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	// bob still works from the head before alice's change.
	listed, err := bs.listedRequests(bg, daveEntry.ID)
	if err != nil || len(listed) == 0 {
		t.Fatalf("dave's requests = %v, %v", listed, err)
	}
	daveEntry.Requests = listed
	if _, err := wsp.UpdateControl(bg, bs.store, bs.view, bs.signer, func(c *wsp.Control) error {
		admitEntry(c, daveEntry)
		return nil
	}); !apperr.Is(wspError(err), apperr.CodeControlForked) {
		t.Fatalf("the second concurrent change must report the fork: %v", err)
	}

	for name, run := range map[string]func() error{
		"members": func() error { _, err := eve.ListMembers(bg); return err },
		"list":    func() error { _, err := eve.ListVariables(bg, "default", ""); return err },
		"write":   func() error { return eve.AddVariable(bg, Env("default"), "", "X", "y") },
		"carol":   func() error { _, err := carol.ListMembers(bg); return err },
		"init":    func() error { _, err := eve.InitializeRepository(bg, InitOptions{}); return err },
	} {
		if err := run(); !apperr.Is(err, apperr.CodeControlForked) {
			t.Fatalf("%s during a fork: %v", name, err)
		}
	}

	if err := alice.AddVariable(bg, Env("default"), "", "AFTER", "ok"); err != nil {
		t.Fatalf("an admin's write during a fork: %v", err)
	}
	cur, err := alice.openControlView(bg)
	if err != nil {
		t.Fatal(err)
	}
	defer cur.Close()
	if len(cur.view.Heads) != 1 {
		t.Fatalf("heads after joining = %d", len(cur.view.Heads))
	}
	members, err := eve.ListMembers(bg)
	if err != nil {
		t.Fatal(err)
	}
	// carol and dave were each approved on one side; the merge keeps both.
	admins := map[string]bool{}
	for _, m := range members {
		admins[m.DeviceID] = m.ManagesMembers
	}
	want := map[string]bool{
		mustMember(t, alice, alice).DeviceID: true,
		mustMember(t, alice, bob).DeviceID:   true,
		mustMember(t, alice, eve).DeviceID:   false,
		string(carolEntry.ID):                false,
		string(daveEntry.ID):                 false,
	}
	if !reflect.DeepEqual(admins, want) {
		t.Fatalf("members after joining = %v, want %v", admins, want)
	}
	if got := listOK(t, eve); got["AFTER"] != "ok" {
		t.Fatalf("eve after joining: %v", got)
	}
}

// An admin whose rights one side revoked is not an admin of every head, so it
// stops like any member until the remaining admin joins the fork. Its
// concurrent approval is discarded with its branch.
func TestControlForkStopsAnAdminDemotedOnOneSide(t *testing.T) {
	t.Parallel()
	alice := newAlice(t)
	bob := approved(t, alice)
	bobID := mustMember(t, alice, bob).DeviceID
	if err := alice.SetRole(bg, bobID, "admin", "", true); err != nil {
		t.Fatal(err)
	}
	dave := newDevice(t, alice)
	requestJoin(t, dave)
	daveEntry := principalOf(t, dave)

	as, err := alice.openSession(bg)
	if err != nil {
		t.Fatal(err)
	}
	defer as.Close()
	bs, err := bob.openSession(bg)
	if err != nil {
		t.Fatal(err)
	}
	defer bs.Close()
	if _, err := wsp.UpdateControl(bg, as.store, as.view, as.signer, func(c *wsp.Control) error {
		for i := range c.Principals {
			if string(c.Principals[i].ID) == bobID {
				c.SetBinding(wsp.Binding{Device: c.Principals[i].ID, Role: "admin"}, false)
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	listed, err := bs.listedRequests(bg, daveEntry.ID)
	if err != nil || len(listed) == 0 {
		t.Fatalf("dave's requests = %v, %v", listed, err)
	}
	daveEntry.Requests = listed
	if _, err := wsp.UpdateControl(bg, bs.store, bs.view, bs.signer, func(c *wsp.Control) error {
		admitEntry(c, daveEntry)
		return nil
	}); !apperr.Is(wspError(err), apperr.CodeControlForked) {
		t.Fatalf("the second concurrent change must report the fork: %v", err)
	}

	if _, err := bob.ListVariables(bg, "default", ""); !apperr.Is(err, apperr.CodeControlForked) {
		t.Fatalf("a demoted admin joined the fork: %v", err)
	}
	if _, err := alice.ListVariables(bg, "default", ""); err != nil {
		t.Fatal(err)
	}
	members, err := bob.ListMembers(bg)
	if err != nil {
		t.Fatal(err)
	}
	if len(members) != 2 {
		t.Fatalf("members after joining = %+v", members)
	}
	for _, m := range members {
		if m.DeviceID == bobID && m.ManagesMembers {
			t.Fatal("the join kept an admin right one side revoked")
		}
	}
	// The discarded approval answered nothing: dave still asks to join.
	requests, err := alice.ListJoinRequests(bg)
	if err != nil {
		t.Fatal(err)
	}
	if len(requests) != 1 || requests[0].DeviceID != string(daveEntry.ID) {
		t.Fatalf("requests after the join = %+v", requests)
	}
	if err := alice.ApproveMember(bg, string(daveEntry.ID), "dave"); err != nil {
		t.Fatal(err)
	}
}

// forkDroppingDave forks the Control: alice adds carol while bob, an admin
// from the older head, removes dave, a plain member who can read KEY. Either
// admin's next operation joins the fork; the removal wins, so dave is dropped.
func forkDroppingDave(t *testing.T) (alice, dave *App) {
	t.Helper()
	alice = newAlice(t)
	bob := approved(t, alice)
	if err := alice.SetRole(bg, mustMember(t, alice, bob).DeviceID, "admin", "", true); err != nil {
		t.Fatal(err)
	}
	dave = approved(t, alice)
	carol := newDevice(t, alice)
	requestJoin(t, carol)
	carolEntry := principalOf(t, carol)
	daveID := mustMember(t, alice, dave).DeviceID

	as, err := alice.openSession(bg)
	if err != nil {
		t.Fatal(err)
	}
	defer as.Close()
	bs, err := bob.openSession(bg)
	if err != nil {
		t.Fatal(err)
	}
	defer bs.Close()
	if _, err := wsp.UpdateControl(bg, as.store, as.view, as.signer, func(c *wsp.Control) error {
		admitEntry(c, carolEntry)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := wsp.UpdateControl(bg, bs.store, bs.view, bs.signer, func(c *wsp.Control) error {
		c.RemovePrincipal(signing.DeviceID(daveID))
		return nil
	}); !apperr.Is(wspError(err), apperr.CodeControlForked) {
		t.Fatalf("the concurrent change must report the fork: %v", err)
	}
	return alice, dave
}

// requireUnreadableBy checks that the key of default is replaced for the
// current readers and that dave can no longer open it.
func requireUnreadableBy(t *testing.T, alice, dave *App) {
	t.Helper()
	cur, err := alice.openSession(bg)
	if err != nil {
		t.Fatal(err)
	}
	resource := cur.resource("default")
	cur.Close()
	requireCurrentKey(t, alice, resource, principalOf(t, dave).ID)
}

// Resolving a fork can drop a member who could read the existing secrets. The
// ciphertext must then be re-encrypted without them, exactly as a removal does.
func TestResolvingAControlForkReencryptsForTheSurvivors(t *testing.T) {
	t.Parallel()
	alice, dave := forkDroppingDave(t)

	// alice's next operation joins the fork.
	if got := listOK(t, alice); got["KEY"] != "v1" {
		t.Fatalf("alice after resolving: %v", got)
	}
	// dave was not on one of the sides, so the resolution drops him and he can
	// no longer decrypt what is stored now.
	if _, err := dave.ListVariables(bg, "default", ""); !apperr.Is(err, apperr.CodeNotMember) {
		t.Fatalf("a dropped member still reads: %v", err)
	}
	requireUnreadableBy(t, alice, dave)
}

// The operation that joined the fork fails, even a read, when re-encryption
// does not finish: the join is not retried, so this is the only moment the
// admin learns to run sync. Sync then finishes the re-encryption.
func TestResolvingAControlForkReportsIncompleteReencryption(t *testing.T) {
	t.Parallel()
	alice, dave := forkDroppingDave(t)
	base := alice.Storage
	alice.Storage = failStatePublishes(base, nil)
	if _, err := alice.ListVariables(bg, "default", ""); !apperr.Is(err, apperr.CodeReencryptIncomplete) {
		t.Fatalf("a read that joined the fork without re-encrypting: %v", err)
	}
	alice.Storage = base
	cur, err := alice.openControlView(bg)
	if err != nil {
		t.Fatal(err)
	}
	cur.Close()
	if cur.head == nil {
		t.Fatal("the join was not published")
	}
	if err := SyncEnvironment(bg, alice, "default"); err != nil {
		t.Fatal(err)
	}
	requireUnreadableBy(t, alice, dave)
}

// An admin whose keys cannot be loaded learns why instead of only seeing the
// fork it could otherwise have joined.
func TestControlForkReportsAnAdminsUnusableKeys(t *testing.T) {
	t.Parallel()
	alice, _ := forkDroppingDave(t)
	alice.Identities = lostBackend{alice.Identities.(*apptest.Identities)}
	_, err := alice.ListMembers(bg)
	requireIdentityUnavailable(t, err, "keyring unavailable")
}

// A promotion published beside another admin's removal of the same device is
// left out of the join, since the removal wins. The promoting admin hears of
// the fork, as for any change the join left out, not that the device it
// promoted is no longer a member.
func TestAPromotionRacingARemovalReportsTheFork(t *testing.T) {
	t.Parallel()
	alice := newAlice(t)
	bob := approved(t, alice)
	if err := alice.SetRole(bg, mustMember(t, alice, bob).DeviceID, "admin", "", true); err != nil {
		t.Fatal(err)
	}
	eve := approved(t, alice)
	eveID := signing.DeviceID(mustMember(t, alice, eve).DeviceID)
	removed := false
	err := bob.changeMembers(bg, false, nil, []policy.Request{{Action: policy.RoleAssign, Target: policy.Target{Role: "admin"}}}, func(s *session, c *wsp.Control) error {
		if !removed {
			removed = true
			// alice removes eve after bob read the Control, before he publishes.
			if err := alice.RemoveMember(bg, string(eveID)); err != nil {
				return err
			}
		}
		if _, member := c.Principal(eveID); !member {
			return apperr.New(apperr.CodeInvalidArgument, "device is not a member", nil)
		}
		c.SetBinding(wsp.Binding{Device: eveID, Role: "admin"}, true)
		return requireAdmin(c)
	})
	if !apperr.Is(err, apperr.CodeControlForked) {
		t.Fatalf("promotion beside a removal = %v, want control_forked", err)
	}
	members, err := bob.ListMembers(bg)
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range members {
		if m.DeviceID == string(eveID) {
			t.Fatalf("the removal did not win the join: %v", members)
		}
	}
}
