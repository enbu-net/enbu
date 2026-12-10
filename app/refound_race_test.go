//go:build fixture

package app

import (
	"context"
	"net/url"
	"slices"
	"testing"

	"github.com/enbu-net/enbu/pkg/apperr"
	"github.com/enbu-net/enbu/pkg/storage"
	"github.com/enbu-net/enbu/pkg/wsp"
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

// failControls fails every Control publish.
type failControls struct{ storage.Store }

func (f failControls) Publish(ctx context.Context, o storage.Object) error {
	if o.Kind == storage.KindControl {
		return apperr.New(apperr.CodeUnavailable, "storage unavailable", nil)
	}
	return f.Store.Publish(ctx, o)
}

// A Control change that raced the founding is carried as the admin follows.
// When storage fails that publish, the admin stays where it was, and the next
// operation carries it.
func TestAFailedControlCarryIsRetried(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	alice, bob, oldURL := refoundPair(t)
	ws, _ := bob.WorkspaceID()
	admin := wsp.Binding{Device: bob.selfDevice(ctx, ws), Role: "admin"}
	next := localStorageURL(t)
	// The genesis still makes bob an admin, as one founded just before
	// another admin took that role away.
	foundForged(t, alice, next, func(_ *session, c *wsp.Control) { c.SetBinding(admin, true) })
	alice.Runtime.OpenStorage = func(raw string) (storage.Store, error) {
		u, err := url.Parse(raw)
		if err != nil {
			return nil, err
		}
		s, err := openLocalStorage(u)
		if err != nil || raw != next {
			return s, err
		}
		return failControls{s}, nil
	}
	if _, err := alice.ListEnvironments(ctx); !apperr.Is(err, apperr.CodeStorageMoved) {
		t.Fatalf("following while the carry fails: %v", err)
	}
	if storageOf(t, alice) != oldURL {
		t.Fatal("alice moved without carrying bob's role")
	}
	alice.Runtime.OpenStorage = nil
	if _, err := alice.ListEnvironments(ctx); err != nil {
		t.Fatal(err)
	}
	if storageOf(t, alice) != next {
		t.Fatal("alice did not follow")
	}
	s, err := alice.openSession(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if slices.Contains(s.head.Bindings, admin) {
		t.Fatal("bob is still an admin where the workspace now is")
	}
}
