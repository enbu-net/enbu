//go:build fixture

package app

import (
	"context"
	"testing"

	"github.com/enbu-net/enbu/pkg/storage"
)

// A write that lands in the old workspace just after an admin named its
// successor was acknowledged, so it must be read where the workspace now
// is: the writer follows and writes it again there, both into an
// environment the admin carried (default) and one only the writer reads
// (ops), which it carries itself.
func TestAWriteRacingAFoundingMovesWithIt(t *testing.T) {
	t.Parallel()
	for _, env := range []string{"default", "ops"} {
		t.Run(env, func(t *testing.T) {
			t.Parallel()
			ctx := context.Background()
			alice, bob, oldURL := refoundPair(t)
			var next string
			hookOld(bob, oldURL, storage.KindState, func() {
				result, err := alice.RefoundWorkspace(ctx, "")
				if err != nil {
					t.Error(err)
					return
				}
				next = result.Storage
			})
			if err := bob.AddVariable(ctx, Env(env), "", "LATE", "yes"); err != nil {
				t.Fatal(err)
			}
			if next == "" || storageOf(t, bob) != next {
				t.Fatalf("bob is at %s, the workspace at %q", storageOf(t, bob), next)
			}
			got, err := bob.ListVariables(ctx, env, "")
			if err != nil || got["LATE"] != "yes" {
				t.Fatalf("bob reads %s %v, %v where the workspace now is", env, got, err)
			}
			if env != "default" {
				return
			}
			if got := listOK(t, alice); got["LATE"] != "yes" {
				t.Fatalf("alice reads %v", got)
			}
		})
	}
}

// A device that asked to join before the workspace was founded again needs
// to do nothing for its request to reach the admins there: the founding
// carries the requests of devices that are no members yet.
func TestFoundingAgainCarriesPendingRequests(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	alice, _, _ := refoundPair(t)
	carol := localDevice(t, alice)
	if _, err := carol.InitializeRepository(ctx, InitOptions{}); err != nil {
		t.Fatal(err)
	}
	if _, err := alice.RefoundWorkspace(ctx, ""); err != nil {
		t.Fatal(err)
	}
	ws, _ := carol.WorkspaceID()
	requests, err := alice.ListJoinRequests(ctx)
	if err != nil || len(requests) != 1 || requests[0].DeviceID != string(carol.selfDevice(ctx, ws)) {
		t.Fatalf("requests where the workspace now is = %+v, %v", requests, err)
	}
}

// An admin founds the workspace again while an environment it reads has
// conflicts: they move with it, to be resolved there.
func TestFoundingAgainCarriesTheAdminsConflicts(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	alice, bob, _ := refoundPair(t)
	cfg, err := alice.loadProject()
	if err != nil {
		t.Fatal(err)
	}
	if alice.Storage, err = alice.openStorage(cfg); err != nil {
		t.Fatal(err)
	}
	raceOnPublish(alice, func() {
		if err := bob.AddVariable(ctx, Env("default"), "", "KEY", "bob"); err != nil {
			t.Error(err)
		}
	})
	if err := alice.AddVariable(ctx, Env("default"), "", "KEY", "alice"); err != nil {
		t.Fatal(err)
	}
	alice.Storage = nil
	if _, err := alice.RefoundWorkspace(ctx, ""); err != nil {
		t.Fatal(err)
	}
	set, err := alice.ListConflicts(ctx, "default")
	if err != nil || len(set.Conflicts) != 1 {
		t.Fatalf("conflicts where the workspace now is = %+v, %v", set, err)
	}
	if err := alice.ResolveConflicts(ctx, "default", set.Heads, []ConflictChoice{{Key: "KEY", Value: "bob"}}); err != nil {
		t.Fatal(err)
	}
	if got, err := bob.ListVariables(ctx, "default", ""); err != nil || got["KEY"] != "bob" {
		t.Fatalf("bob reads %v, %v", got, err)
	}
}
