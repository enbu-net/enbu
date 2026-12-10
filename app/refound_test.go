//go:build fixture

package app

import (
	"context"
	"testing"

	"github.com/enbu-net/enbu/pkg/apperr"
	"github.com/enbu-net/enbu/pkg/config"
	"github.com/enbu-net/enbu/pkg/storage"
)

// An admin founds the workspace again in new storage: the members, roles and
// the environments it reads move there under a new genesis. Another member
// follows by itself on its next operation, trusting the new genesis with no
// one to confirm it, and carries the environment the admin could not read.
func TestAWorkspaceFoundedAgainIsFollowed(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	oldURL := localStorageURL(t)
	alice := localDevice(t, nil)
	if _, err := alice.InitializeRepository(ctx, InitOptions{Storage: &oldURL}); err != nil {
		t.Fatal(err)
	}
	if err := alice.AddVariable(ctx, Env("default"), "", "KEY", "v1"); err != nil {
		t.Fatal(err)
	}
	bob := localDevice(t, alice)
	if _, err := bob.InitializeRepository(ctx, InitOptions{}); err != nil {
		t.Fatal(err)
	}
	ws, _ := bob.WorkspaceID()
	bobID := string(bob.selfDevice(ctx, ws))
	if err := alice.ApproveMember(ctx, bobID, ""); err != nil {
		t.Fatal(err)
	}
	// ops is bob's alone: alice restricts it, makes bob its editor and
	// leaves it.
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
	aliceID := string(alice.selfDevice(ctx, ws))
	if err := alice.SetRole(ctx, aliceID, editorRole, "ops", false); err != nil {
		t.Fatal(err)
	}
	oldGenesis := genesisOf(t, alice)

	if _, err := bob.RefoundWorkspace(ctx, ""); !apperr.Is(err, apperr.CodeAccessDenied) {
		t.Fatalf("a member founding the workspace again: %v", err)
	}
	result, err := alice.RefoundWorkspace(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	newURL, _ := NextStorageURL(oldURL)
	if result.Storage != newURL || result.Carried != 1 || result.Left != 1 {
		t.Fatalf("result = %+v, want storage %s, 1 carried and 1 left", result, newURL)
	}
	if storageOf(t, alice) != newURL || genesisOf(t, alice) == oldGenesis || genesisOf(t, alice) != result.ControlGenesis {
		t.Fatalf("alice's enbu.toml was not moved")
	}
	if got := listOK(t, alice); got["KEY"] != "v1" {
		t.Fatalf("alice reads %v", got)
	}

	// bob, still on the old enbu.toml, follows and carries ops.
	got, err := bob.ListVariables(ctx, "ops", "")
	if err != nil || got["OPS"] != "secret" {
		t.Fatalf("bob reads ops %v, %v", got, err)
	}
	if storageOf(t, bob) != newURL || genesisOf(t, bob) != result.ControlGenesis {
		t.Fatal("bob did not follow")
	}
	if got := listOK(t, bob); got["KEY"] != "v1" {
		t.Fatalf("bob reads %v", got)
	}
	members, err := alice.ListMembers(ctx)
	if err != nil || len(members) != 2 {
		t.Fatalf("members after founding again: %v, %v", members, err)
	}
	// The new storage holds a single Control: no history came along.
	store, err := alice.openStorage(&config.ProjectConfig{Storage: newURL})
	if err != nil {
		t.Fatal(err)
	}
	if controls, err := store.Discover(ctx, storage.KindControl, ""); err != nil || len(controls) != 1 {
		t.Fatalf("new storage holds %d Controls, %v", len(controls), err)
	}

	if usage, err := alice.ControlUsage(ctx); err != nil || usage.Controls != 1 || usage.NearLimit {
		t.Fatalf("usage of the new workspace = %+v, %v", usage, err)
	}

	// An old enbu.toml, as Git might bring back, follows the successor
	// again: this device recorded leaving that genesis for it.
	cfg, err := alice.loadProject()
	if err != nil {
		t.Fatal(err)
	}
	cfg.Storage, cfg.ControlGenesis = oldURL, oldGenesis
	if err := config.SaveProjectTo(alice.RepositoryDir, cfg); err != nil {
		t.Fatal(err)
	}
	if _, err := alice.ListMembers(ctx); err != nil {
		t.Fatalf("the old trust root after following: %v", err)
	}
	if storageOf(t, alice) != newURL || genesisOf(t, alice) != result.ControlGenesis {
		t.Fatal("an old enbu.toml was not moved again")
	}
}

func TestNextStorageURL(t *testing.T) {
	t.Parallel()
	for in, want := range map[string]string{
		"oci://ghcr.io/o/r-enbu":                  "oci://ghcr.io/o/r-enbu-2",
		"oci://ghcr.io/o/r-enbu-2":                "oci://ghcr.io/o/r-enbu-3",
		"s3://bucket/team/?region=ap-northeast-1": "s3://bucket/team-2?region=ap-northeast-1",
		"s3://bucket":                             "s3://bucket/enbu-2",
	} {
		if got, err := NextStorageURL(in); err != nil || got != want {
			t.Errorf("NextStorageURL(%q) = %q, %v, want %q", in, got, err, want)
		}
	}
}

// The usage of a Control load counts against the limits it read with.
func TestControlUsageNearTheLimit(t *testing.T) {
	t.Parallel()
	alice := newAlice(t)
	approved(t, alice)
	alice.Limits.Protocol.Controls = 3
	usage, err := alice.ControlUsage(bg)
	if err != nil {
		t.Fatal(err)
	}
	if usage.Controls != 2 || usage.MaxControls != 3 || usage.NearLimit {
		t.Fatalf("usage = %+v", usage)
	}
	alice.Limits.Protocol.Controls = 2
	if usage, err = alice.ControlUsage(bg); err != nil || !usage.NearLimit {
		t.Fatalf("usage = %+v, %v", usage, err)
	}
}
