//go:build fixture

package app

import (
	"context"
	"testing"

	"github.com/enbu-net/enbu/pkg/apperr"
	"github.com/enbu-net/enbu/pkg/config"
	"github.com/enbu-net/enbu/pkg/wsp"
)

// refoundPair is alice, an admin, and bob, a member who alone may read and
// write the restricted environment ops, in a workspace at oldURL.
func refoundPair(t *testing.T) (alice, bob *App, oldURL string) {
	t.Helper()
	ctx := context.Background()
	oldURL = localStorageURL(t)
	alice = localDevice(t, nil)
	if _, err := alice.InitializeRepository(ctx, InitOptions{Storage: &oldURL}); err != nil {
		t.Fatal(err)
	}
	bob = localDevice(t, alice)
	if _, err := bob.InitializeRepository(ctx, InitOptions{}); err != nil {
		t.Fatal(err)
	}
	ws, _ := bob.WorkspaceID()
	bobID := string(bob.selfDevice(ctx, ws))
	if err := alice.ApproveMember(ctx, bobID, ""); err != nil {
		t.Fatal(err)
	}
	if err := alice.CreateEnvironment(ctx, "ops"); err != nil {
		t.Fatal(err)
	}
	if err := alice.AddVariable(ctx, Env("ops"), "", "OPS", "secret"); err != nil {
		t.Fatal(err)
	}
	if err := alice.RestrictEnvironment(ctx, "ops", true); err != nil {
		t.Fatal(err)
	}
	if err := alice.SetRole(ctx, bobID, editorRole, "ops", true); err != nil {
		t.Fatal(err)
	}
	if err := alice.SetRole(ctx, string(alice.selfDevice(ctx, ws)), editorRole, "ops", false); err != nil {
		t.Fatal(err)
	}
	return alice, bob, oldURL
}

// foundForged publishes, at url, a genesis founded from alice's Control head
// as change edits it, and names it as the successor.
func foundForged(t *testing.T, alice *App, url string, change func(s *session, c *wsp.Control)) {
	t.Helper()
	ctx := context.Background()
	s, err := alice.openSession(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.loadEnvironments(ctx); err != nil {
		t.Fatal(err)
	}
	c := s.head.Control
	c.Principals = append([]wsp.Principal(nil), c.Principals...)
	change(s, &c)
	blob, genesis, err := wsp.NewGenesisFrom(&c, url, s.signer)
	if err != nil {
		t.Fatal(err)
	}
	next := *s.cfg
	next.Storage = url
	target, err := alice.openStorage(&next)
	if err != nil {
		t.Fatal(err)
	}
	if err := wsp.PublishGenesis(ctx, target, blob); err != nil {
		t.Fatal(err)
	}
	// Named as a rule-breaking admin would, without the checks
	// nameSuccessor makes.
	v, err := s.publishMemberChange(ctx, false, func(_ *session, c *wsp.Control) error {
		c.Successor = &wsp.Successor{Genesis: genesis, Storage: url}
		return nil
	})
	s.Close()
	if err != nil {
		t.Fatal(err)
	}
	if err := alice.acceptControlHead(ctx, v); err != nil {
		t.Fatal(err)
	}
}

// An admin who may not read ops cannot found the workspace again as its
// reader: devices refuse to follow a genesis that lets anyone read what the
// Control head did not, and stay where they are.
func TestAFoundingThatWidensReadersIsNotFollowed(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	alice, bob, oldURL := refoundPair(t)
	ws, _ := alice.WorkspaceID()
	aliceID := alice.selfDevice(ctx, ws)
	foundForged(t, alice, localStorageURL(t), func(s *session, c *wsp.Control) {
		// alice cannot read ops, so it is the environment she does not see.
		for _, e := range c.Envs {
			if e.Resource != s.resource("default") {
				c.SetBinding(wsp.Binding{Device: aliceID, Role: editorRole, Env: e.Resource}, true)
			}
		}
	})
	if _, err := bob.ListVariables(ctx, "ops", ""); !apperr.Is(err, apperr.CodeStorageMoved) {
		t.Fatalf("bob following a widening genesis: %v", err)
	}
	if storageOf(t, bob) != oldURL {
		t.Fatal("bob moved to a genesis that widens its readers")
	}
}

// A carry that fails leaves the device on the old workspace, trusting the old
// genesis, so its next operation tries again instead of stranding what it
// did not carry.
func TestAFailedCarryLeavesTheDeviceWhereItWas(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	alice, bob, oldURL := refoundPair(t)
	oldGenesis := genesisOf(t, bob)
	ws, _ := bob.WorkspaceID()
	bobID := bob.selfDevice(ctx, ws)
	// A genesis without bob: bob reads ops but may not write it there.
	foundForged(t, alice, localStorageURL(t), func(_ *session, c *wsp.Control) {
		c.RemovePrincipal(bobID)
	})
	for range 2 {
		if _, err := bob.ListVariables(ctx, "ops", ""); !apperr.Is(err, apperr.CodeStorageMoved) {
			t.Fatalf("bob following a genesis without him: %v", err)
		}
		if storageOf(t, bob) != oldURL || genesisOf(t, bob) != oldGenesis {
			t.Fatal("bob's enbu.toml moved before he carried what he reads")
		}
	}
}

// A device away while the workspace was founded again twice follows both
// moves and carries what only it may write into the last.
func TestFollowingTwoFoundingsCarriesIntoTheLast(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	alice, bob, _ := refoundPair(t)
	if _, err := alice.RefoundWorkspace(ctx, ""); err != nil {
		t.Fatal(err)
	}
	last, err := alice.RefoundWorkspace(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	got, err := bob.ListVariables(ctx, "ops", "")
	if err != nil || got["OPS"] != "secret" {
		t.Fatalf("bob reads ops %v, %v", got, err)
	}
	if storageOf(t, bob) != last.Storage || genesisOf(t, bob) != last.ControlGenesis {
		t.Fatal("bob did not reach the last founding")
	}
}

// A device that asked to join from an enbu.toml naming the old workspace
// brings its request along when its wait follows, so an admin sees it.
func TestARequestFiledBeforeFoundingAgainReachesTheAdmins(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	alice, _, _ := refoundPair(t)
	carol := localDevice(t, alice)
	if _, err := alice.RefoundWorkspace(ctx, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := carol.InitializeRepository(ctx, InitOptions{}); err != nil {
		t.Fatal(err)
	}
	if _, err := carol.ListEnvironments(ctx); !apperr.Is(err, apperr.CodeNotMember) {
		t.Fatalf("carol before approval: %v", err)
	}
	ws, _ := carol.WorkspaceID()
	requests, err := alice.ListJoinRequests(ctx)
	if err != nil || len(requests) != 1 || requests[0].DeviceID != string(carol.selfDevice(ctx, ws)) {
		t.Fatalf("requests where the workspace now is = %+v, %v", requests, err)
	}
}

// A file pulled before the workspace was founded again still has a base
// afterwards: the carried revision holds the same bytes, so an edit here
// pushes instead of reading as a conflict.
func TestAFilePulledBeforeFoundingAgainStillPushes(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	alice, bob, _ := refoundPair(t)
	if err := alice.AddVariable(ctx, Env("default"), "", "KEY", "one"); err != nil {
		t.Fatal(err)
	}
	if _, err := bob.PullToFolder(ctx, "default", PullOptions{ConfirmAll: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := alice.RefoundWorkspace(ctx, ""); err != nil {
		t.Fatal(err)
	}
	if got, err := bob.ListVariables(ctx, "default", ""); err != nil || got["KEY"] != "one" {
		t.Fatalf("bob reads default %v, %v", got, err)
	}
	writeHere(t, bob, ".env", "KEY=two\n")
	if res, err := bob.PushFiles(ctx, Env("default"), PushOptions{}); err != nil || len(res.Pushed) != 1 {
		t.Fatalf("bob's edit after founding again: %+v, %v", res, err)
	}
	if got := listOK(t, alice); got["KEY"] != "two" {
		t.Fatalf("alice reads %v", got)
	}
}

// A retry reuses its genesis only while the head lists the same members: a
// member removed since must not come back in the new workspace.
func TestARefoundRetryRefusesAGenesisOfOtherMembers(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	alice, _, _ := refoundPair(t)
	carol := localDevice(t, alice)
	if _, err := carol.InitializeRepository(ctx, InitOptions{}); err != nil {
		t.Fatal(err)
	}
	ws, _ := carol.WorkspaceID()
	carolID := string(carol.selfDevice(ctx, ws))
	if err := alice.ApproveMember(ctx, carolID, ""); err != nil {
		t.Fatal(err)
	}
	url := localStorageURL(t)
	if _, _, err := alice.foundSuccessor(ctx, url); err != nil {
		t.Fatal(err)
	}
	if err := alice.RemoveMember(ctx, carolID); err != nil {
		t.Fatal(err)
	}
	if _, err := alice.RefoundWorkspace(ctx, url); !apperr.Is(err, apperr.CodeIncompatibleStorage) {
		t.Fatalf("retrying over a genesis that still lists carol: %v", err)
	}
}

// Another checkout of the workspace on the same device, whose enbu.toml still
// names the old genesis after this device moved its trust, follows too
// instead of stopping on a changed trust root.
func TestAnotherCheckoutFollowsTheSameFounding(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	alice, bob, _ := refoundPair(t)
	other := &App{RepositoryDir: t.TempDir(), Identities: bob.Identities, DataDir: bob.DataDir}
	cfg, err := bob.loadProject()
	if err != nil {
		t.Fatal(err)
	}
	if err := config.SaveProjectTo(other.RepositoryDir, cfg); err != nil {
		t.Fatal(err)
	}
	result, err := alice.RefoundWorkspace(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := bob.ListVariables(ctx, "ops", ""); err != nil {
		t.Fatal(err)
	}
	got, err := other.ListVariables(ctx, "ops", "")
	if err != nil || got["OPS"] != "secret" {
		t.Fatalf("the other checkout reads ops %v, %v", got, err)
	}
	if storageOf(t, other) != result.Storage {
		t.Fatal("the other checkout did not follow")
	}
}

// An environment with conflicts cannot move: the device that would carry it
// stops with the conflict, resolves it where the workspace is, and then
// follows and carries the decided content.
func TestConflictsAreResolvedBeforeFollowing(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	alice, bob, _ := refoundPair(t)
	other := localDevice(t, bob)
	other.Identities = bob.Identities
	// bob's write and another checkout's write of the same key race, which
	// leaves ops, which only bob reads, with a conflict.
	cfg, err := bob.loadProject()
	if err != nil {
		t.Fatal(err)
	}
	if bob.Storage, err = bob.openStorage(cfg); err != nil {
		t.Fatal(err)
	}
	raceOnPublish(bob, func() {
		if err := other.EditVariable(ctx, Env("ops"), "", "OPS", "two"); err != nil {
			t.Error(err)
		}
	})
	if err := bob.EditVariable(ctx, Env("ops"), "", "OPS", "one"); err != nil {
		t.Fatal(err)
	}
	bob.Storage = nil
	if set, err := bob.ListConflicts(ctx, "ops"); err != nil || len(set.Conflicts) != 1 {
		t.Fatalf("conflicts in ops = %+v, %v", set, err)
	}
	if _, err := alice.RefoundWorkspace(ctx, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := bob.ListVariables(ctx, "ops", ""); !apperr.Is(err, apperr.CodeEditConflict) {
		t.Fatalf("following with a conflict: %v", err)
	}
	keys := &countingKeys{IdentityStore: bob.Identities}
	bob.Identities = keys
	snapshot, err := bob.ReadWorkspace(ctx)
	if err != nil || snapshot.Environment != "ops" || snapshot.Conflicts == nil {
		t.Fatalf("the desktop's snapshot while ops stops the follow = %+v, %v", snapshot, err)
	}
	set, err := bob.ListConflicts(ctx, "ops")
	if err != nil {
		t.Fatal(err)
	}
	if err := bob.ResolveConflicts(ctx, "ops", set.Heads, []ConflictChoice{{Key: "OPS", Value: "two"}}); err != nil {
		t.Fatal(err)
	}
	got, err := bob.ListVariables(ctx, "ops", "")
	if err != nil || got["OPS"] != "two" {
		t.Fatalf("bob reads ops %v, %v after resolving", got, err)
	}
	if n := keys.open.Load(); n != 0 {
		t.Fatalf("%d signing keys left open", n)
	}
}

// Naming a successor whose genesis lists a member removed since it was
// founded is refused before anything names it.
func TestNamingASuccessorChecksItsMembers(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	alice, _, _ := refoundPair(t)
	carol := localDevice(t, alice)
	if _, err := carol.InitializeRepository(ctx, InitOptions{}); err != nil {
		t.Fatal(err)
	}
	ws, _ := carol.WorkspaceID()
	carolID := string(carol.selfDevice(ctx, ws))
	if err := alice.ApproveMember(ctx, carolID, ""); err != nil {
		t.Fatal(err)
	}
	successor, _, err := alice.foundSuccessor(ctx, localStorageURL(t))
	if err != nil {
		t.Fatal(err)
	}
	if err := alice.RemoveMember(ctx, carolID); err != nil {
		t.Fatal(err)
	}
	if err := alice.nameSuccessor(ctx, successor); !apperr.Is(err, apperr.CodeConflict) {
		t.Fatalf("naming a genesis that lists a removed member: %v", err)
	}
}
