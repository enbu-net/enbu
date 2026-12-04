//go:build fixture

package app

import (
	"context"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/enbu-net/enbu/app/apptest"
	"github.com/enbu-net/enbu/pkg/apperr"
	"github.com/enbu-net/enbu/pkg/config"
)

func localStorageURL(t *testing.T) string {
	t.Helper()
	u, _ := localStorage(t)
	return u
}

// localStorage returns a local:// URL and the directory it names.
func localStorage(t *testing.T) (string, string) {
	t.Helper()
	dir := t.TempDir()
	path := "/" + strings.TrimPrefix(filepath.ToSlash(dir), "/")
	return (&url.URL{Scheme: "local", Path: path}).String(), dir
}

// localDevice is a device that opens storage by the URL in its enbu.toml.
func localDevice(t *testing.T, cfgFrom *App) *App {
	t.Helper()
	d := &App{RepositoryDir: t.TempDir(), Identities: &apptest.Identities{}, DataDir: t.TempDir()}
	if cfgFrom != nil {
		cfg, err := cfgFrom.loadProject()
		if err != nil {
			t.Fatal(err)
		}
		cfg.Environments = nil
		if err := config.SaveProjectTo(d.RepositoryDir, cfg); err != nil {
			t.Fatal(err)
		}
	}
	return d
}

func storageOf(t *testing.T, a *App) string {
	t.Helper()
	cfg, err := a.loadProject()
	if err != nil {
		t.Fatal(err)
	}
	return cfg.Storage
}

// After an admin moves the workspace, a device still holding the old
// enbu.toml finds the move in the Control and follows it: it copies what the
// new storage lacks (a write that landed in the old storage after the copy
// included), saves the new URL, and writes where everyone reads.
func TestADeviceFollowsAStorageMigration(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	oldURL, newURL := localStorageURL(t), localStorageURL(t)
	alice := localDevice(t, nil)
	if _, err := alice.InitializeRepository(ctx, InitOptions{Storage: &oldURL}); err != nil {
		t.Fatal(err)
	}
	if err := alice.AddVariable(ctx, Env("default"), "", "KEY", "v1"); err != nil {
		t.Fatal(err)
	}
	join := func() *App {
		d := localDevice(t, alice)
		if _, err := d.InitializeRepository(ctx, InitOptions{}); err != nil {
			t.Fatal(err)
		}
		ws, _ := d.WorkspaceID()
		if err := alice.ApproveMember(ctx, string(d.selfDevice(context.Background(), ws)), ""); err != nil {
			t.Fatal(err)
		}
		return d
	}
	bob, carol := join(), join()
	if got := listOK(t, bob); got["KEY"] != "v1" {
		t.Fatalf("bob reads %v", got)
	}

	if err := alice.ChangeStorage(ctx, newURL); err != nil {
		t.Fatal(err)
	}
	if got := storageOf(t, alice); got != newURL {
		t.Fatalf("alice's storage is %s", got)
	}

	// carol, still on the old storage, writes there without looking.
	setStorageURL(carol, oldURL)
	if err := carol.AddVariable(ctx, Env("default"), "", "LATE", "carol"); err != nil {
		t.Fatal(err)
	}
	setStorageURL(carol, "")

	// bob's next operation follows the move and writes in the new storage.
	if err := bob.AddVariable(ctx, Env("default"), "", "BOB", "bob"); err != nil {
		t.Fatal(err)
	}
	if got := storageOf(t, bob); got != newURL {
		t.Fatalf("bob did not follow the move: %s", got)
	}
	// carol follows too, bringing her late write along.
	if got := listOK(t, carol); got["BOB"] != "bob" || got["LATE"] != "carol" {
		t.Fatalf("carol reads %v", got)
	}
	if got := storageOf(t, carol); got != newURL {
		t.Fatalf("carol did not follow the move: %s", got)
	}
	if got := listOK(t, alice); got["KEY"] != "v1" || got["BOB"] != "bob" || got["LATE"] != "carol" {
		t.Fatalf("alice reads %v", got)
	}
}

// A device that cannot reach the new storage says where the workspace moved,
// keeps its enbu.toml, and follows once the storage is reachable. A storage
// override keeps a device where it is.
func TestADeviceThatCannotFollowSaysWhereTheWorkspaceMoved(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	oldURL := localStorageURL(t)
	newURL, dir := localStorage(t)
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
	if err := alice.ApproveMember(ctx, string(bob.selfDevice(context.Background(), ws)), ""); err != nil {
		t.Fatal(err)
	}
	if err := alice.ChangeStorage(ctx, newURL); err != nil {
		t.Fatal(err)
	}

	setStorageURL(bob, oldURL)
	if got := listOK(t, bob); got["KEY"] != "v1" {
		t.Fatalf("bob reads %v through the override", got)
	}
	setStorageURL(bob, "")
	if got := storageOf(t, bob); got != oldURL {
		t.Fatalf("an override moved bob to %s", got)
	}

	if err := os.Rename(dir, dir+".away"); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dir, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	_, err := bob.ListVariables(ctx, "default", "")
	if !apperr.Is(err, apperr.CodeStorageMoved) || apperr.PayloadOf(err).Params["storage"] != newURL {
		t.Fatalf("unreachable new storage: %v", err)
	}
	if got := storageOf(t, bob); got != oldURL {
		t.Fatalf("a failed move changed bob's storage to %s", got)
	}
	if err := os.Remove(dir); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(dir+".away", dir); err != nil {
		t.Fatal(err)
	}
	if got := listOK(t, bob); got["KEY"] != "v1" {
		t.Fatalf("bob reads %v after following", got)
	}
	if got := storageOf(t, bob); got != newURL {
		t.Fatalf("bob did not follow: %s", got)
	}
}

// A request an admin rejected after a migration stays rejected when another
// device follows the move: following copies no join requests.
func TestFollowingAMigrationDoesNotBringBackARejectedRequest(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	oldURL, newURL := localStorageURL(t), localStorageURL(t)
	alice := localDevice(t, nil)
	if _, err := alice.InitializeRepository(ctx, InitOptions{Storage: &oldURL}); err != nil {
		t.Fatal(err)
	}
	bob := localDevice(t, alice)
	if _, err := bob.InitializeRepository(ctx, InitOptions{}); err != nil {
		t.Fatal(err)
	}
	ws, _ := bob.WorkspaceID()
	if err := alice.ApproveMember(ctx, string(bob.selfDevice(ctx, ws)), ""); err != nil {
		t.Fatal(err)
	}
	carol := localDevice(t, alice)
	if _, err := carol.InitializeRepository(ctx, InitOptions{}); err != nil {
		t.Fatal(err)
	}
	if err := alice.ChangeStorage(ctx, newURL); err != nil {
		t.Fatal(err)
	}
	if n, err := alice.RejectJoinRequest(ctx, string(carol.selfDevice(ctx, ws))); err != nil || n != 1 {
		t.Fatalf("rejected %d: %v", n, err)
	}
	listOK(t, bob) // follows the move
	if storageOf(t, bob) != newURL {
		t.Fatal("bob did not follow")
	}
	if requests, err := alice.ListJoinRequests(ctx); err != nil || len(requests) != 0 {
		t.Fatalf("requests after bob followed = %+v, %v", requests, err)
	}
}

func TestARequestFiledInTheOldStorageReachesTheNewOne(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	oldURL, newURL := localStorageURL(t), localStorageURL(t)
	alice := localDevice(t, nil)
	if _, err := alice.InitializeRepository(ctx, InitOptions{Storage: &oldURL}); err != nil {
		t.Fatal(err)
	}
	carol := localDevice(t, alice) // keeps the enbu.toml naming the old storage
	if err := alice.ChangeStorage(ctx, newURL); err != nil {
		t.Fatal(err)
	}
	if _, err := carol.InitializeRepository(ctx, InitOptions{}); err != nil {
		t.Fatal(err)
	}
	if _, err := carol.ListEnvironments(ctx); !apperr.Is(err, apperr.CodeNotMember) {
		t.Fatalf("carol before approval: %v", err)
	}
	if storageOf(t, carol) != newURL {
		t.Fatal("carol did not follow")
	}
	ws, _ := carol.WorkspaceID()
	requests, err := alice.ListJoinRequests(ctx)
	if err != nil || len(requests) != 1 || requests[0].DeviceID != string(carol.selfDevice(ctx, ws)) {
		t.Fatalf("requests in the new storage = %+v, %v", requests, err)
	}
}
