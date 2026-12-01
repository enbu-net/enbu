//go:build fixture

package app

import (
	"context"
	"net/url"
	"path/filepath"
	"strings"
	"testing"

	"github.com/enbu-net/enbu/app/apptest"
	"github.com/enbu-net/enbu/pkg/config"
)

func localStorageURL(t *testing.T) string {
	t.Helper()
	path := "/" + strings.TrimPrefix(filepath.ToSlash(t.TempDir()), "/")
	return (&url.URL{Scheme: "local", Path: path}).String()
}

// localDevice is a device that opens storage by the URL in its enbu.toml.
func localDevice(t *testing.T, cfgFrom *App) *App {
	t.Helper()
	d := &App{RepositoryDir: t.TempDir(), Identities: &apptest.Identities{}, CheckpointDir: t.TempDir()}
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
	ctx := context.Background()
	oldURL, newURL := localStorageURL(t), localStorageURL(t)
	alice := localDevice(t, nil)
	if _, err := alice.InitializeRepository(ctx, InitOptions{Storage: &oldURL}); err != nil {
		t.Fatal(err)
	}
	if err := alice.AddSecret(ctx, "default", "KEY", "v1"); err != nil {
		t.Fatal(err)
	}
	join := func() *App {
		d := localDevice(t, alice)
		if _, err := d.InitializeRepository(ctx, InitOptions{}); err != nil {
			t.Fatal(err)
		}
		ws, _ := d.WorkspaceID()
		if err := alice.ApproveMember(ctx, string(d.selfDevice(ws)), ""); err != nil {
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
	carol.StorageURL = oldURL
	if err := carol.AddSecret(ctx, "default", "LATE", "carol"); err != nil {
		t.Fatal(err)
	}
	carol.StorageURL = ""

	// bob's next operation follows the move and writes in the new storage.
	if err := bob.AddSecret(ctx, "default", "BOB", "bob"); err != nil {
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
