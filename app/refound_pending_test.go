//go:build fixture

package app

import (
	"context"
	"encoding/base64"
	"fmt"
	"maps"
	"testing"

	"github.com/enbu-net/enbu/pkg/apperr"
	"github.com/enbu-net/enbu/pkg/config"
	"github.com/enbu-net/enbu/pkg/environment"
	"github.com/enbu-net/enbu/pkg/wsp"
	"github.com/opencontainers/go-digest"
)

// stopAfterNaming founds the workspace again from alice up to naming the
// successor as pending, as an admin whose connection drops before it carried
// anything.
func stopAfterNaming(t *testing.T, alice *App) *wsp.Successor {
	t.Helper()
	ctx := context.WithValue(context.Background(), finishingKey{}, true)
	successor, moved, err := alice.foundSuccessor(ctx, "")
	if err != nil || moved {
		t.Fatalf("founding: moved %v, %v", moved, err)
	}
	pending := *successor
	pending.Pending = true
	if err := alice.nameSuccessor(ctx, &pending, true); err != nil {
		t.Fatal(err)
	}
	return &pending
}

// While the founder carries, a write would land where nobody carries it
// from: every device refuses writes until the founding is named carried,
// and the founder's next operation finishes it.
func TestWritesWaitForAFoundingToFinish(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	alice, bob, oldURL := refoundPair(t)
	pending := stopAfterNaming(t, alice)
	err := bob.AddVariable(ctx, Env("default"), "", "LATE", "yes")
	if !apperr.Is(err, apperr.CodeStorageMoved) {
		t.Fatalf("writing while founding: %v", err)
	}
	if storageOf(t, bob) != oldURL {
		t.Fatal("bob followed a founding still carrying")
	}
	if _, err := alice.ListEnvironments(ctx); err != nil {
		t.Fatal(err)
	}
	if storageOf(t, alice) != pending.Storage {
		t.Fatal("the founder's next operation did not finish the founding")
	}
	if err := bob.AddVariable(ctx, Env("default"), "", "LATE", "yes"); err != nil {
		t.Fatal(err)
	}
	if storageOf(t, bob) != pending.Storage {
		t.Fatal("bob did not follow the finished founding")
	}
	if got := listOK(t, alice); got["LATE"] != "yes" {
		t.Fatalf("alice reads %v", got)
	}
}

// Only the founder finishes on its own: another admin's operation leaves the
// founding as it is rather than carry beside it, until that admin founds
// again, which finishes it.
func TestOnlyTheFounderFinishesAFounding(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	alice, bob, oldURL := refoundPair(t)
	ws, _ := bob.WorkspaceID()
	if err := alice.SetRole(ctx, string(bob.selfDevice(ctx, ws)), "admin", "", true); err != nil {
		t.Fatal(err)
	}
	pending := stopAfterNaming(t, alice)
	if _, err := bob.ListEnvironments(ctx); err != nil {
		t.Fatal(err)
	}
	if storageOf(t, bob) != oldURL {
		t.Fatal("bob moved while the founder had not finished")
	}
	s, err := bob.openControlView(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if pendingSuccessor(s.head.Successor) == nil {
		t.Fatal("bob finished alice's founding")
	}
	// alice lost her device: bob finishes it by founding again.
	result, err := bob.RefoundWorkspace(ctx, "")
	if err != nil || result.Storage != pending.Storage || storageOf(t, bob) != pending.Storage {
		t.Fatalf("finishing alice's founding: %+v, %v", result, err)
	}
}

// A device that is a member where its enbu.toml points, but was removed
// where the workspace was founded again, once or twice since, can only ask
// to join again: its request reaches the admins where the chain ends.
func TestADeviceRemovedAfterFoundingAgainAsksAgain(t *testing.T) {
	t.Parallel()
	for foundings := 1; foundings <= 2; foundings++ {
		t.Run(fmt.Sprintf("founded-%d", foundings), func(t *testing.T) {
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
			for range foundings {
				if _, err := alice.RefoundWorkspace(ctx, ""); err != nil {
					t.Fatal(err)
				}
			}
			if err := alice.RemoveMember(ctx, carolID); err != nil {
				t.Fatal(err)
			}
			result, err := carol.InitializeRepository(ctx, InitOptions{})
			if err != nil || !result.Pending {
				t.Fatalf("asking again: %+v, %v", result, err)
			}
			requests, err := alice.ListJoinRequests(ctx)
			if err != nil || len(requests) != 1 || requests[0].DeviceID != carolID {
				t.Fatalf("requests where the workspace now is = %+v, %v", requests, err)
			}
			if err := alice.ApproveMember(ctx, carolID, ""); err != nil {
				t.Fatal(err)
			}
			if _, err := carol.ListEnvironments(ctx); err != nil {
				t.Fatal(err)
			}
		})
	}
}

// A write under way when the founding was named pending lands after the
// founder carried, and the founding stops there. Resuming it carries that
// write too: what the successor holds is what the founder carried before.
func TestAResumedFoundingCarriesWhatLandedSinceItStopped(t *testing.T) {
	t.Parallel()
	ctx := context.WithValue(context.Background(), finishingKey{}, true)
	alice, bob, _ := refoundPair(t)
	if err := alice.AddVariable(ctx, Env("default"), "", "EARLY", "yes"); err != nil {
		t.Fatal(err)
	}
	pending := stopAfterNaming(t, alice)
	if _, err := alice.carryWhileFounding(ctx, pending); err != nil {
		t.Fatal(err)
	}
	// bob's write checked before the naming and publishes only now.
	s, err := bob.openSession(ctx)
	if err != nil {
		t.Fatal(err)
	}
	resource := s.resource("default")
	r, err := s.readResource(ctx, resource, false)
	if err != nil {
		t.Fatal(err)
	}
	content := maps.Clone(r.content)
	content[environment.FileKey(".env")] = base64.StdEncoding.EncodeToString([]byte("EARLY=yes\nLATE=yes\n"))
	if _, err := s.writeState(ctx, resource, content, r.parents()); err != nil {
		t.Fatal(err)
	}
	s.Close()
	if _, err := alice.ListEnvironments(context.Background()); err != nil {
		t.Fatal(err)
	}
	if storageOf(t, alice) != pending.Storage {
		t.Fatal("the founder's next operation did not finish the founding")
	}
	if got := listOK(t, alice); got["LATE"] != "yes" {
		t.Fatalf("alice reads %v where the workspace now is", got)
	}
}

// While the Control is forked, a session stays where it is: a write there
// is refused while any head names a successor, which its founder may
// already have carried to, pending or not.
func TestAForkNamingASuccessorRefusesWrites(t *testing.T) {
	t.Parallel()
	g := digest.SHA384.FromString("next")
	named := &wsp.Verified{Successor: &wsp.Successor{Genesis: g, Storage: "s3://bucket/next"}}
	other := &wsp.Verified{}
	s := &session{cfg: &config.ProjectConfig{ControlGenesis: string(digest.SHA384.FromString("old"))}, view: &wsp.ControlView{Heads: []*wsp.Verified{other, named}}}
	if err := s.refuseWhileFounding(); !apperr.Is(err, apperr.CodeStorageMoved) {
		t.Fatalf("writing on a fork naming a successor: %v", err)
	}
	s.view.Heads = []*wsp.Verified{other, other}
	if err := s.refuseWhileFounding(); err != nil {
		t.Fatalf("writing on a fork naming none: %v", err)
	}
}

// Resuming a founding whose successor already holds an environment's
// conflicts keeps them: the base is what the conflicted heads settle to,
// and the conflict moves on to be resolved there.
func TestAResumedFoundingKeepsCarriedConflicts(t *testing.T) {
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
	pending := stopAfterNaming(t, alice)
	if _, err := alice.carryWhileFounding(context.WithValue(ctx, finishingKey{}, true), pending); err != nil {
		t.Fatal(err)
	}
	if _, err := alice.ListEnvironments(ctx); err != nil {
		t.Fatal(err)
	}
	if storageOf(t, alice) != pending.Storage {
		t.Fatal("the founder's next operation did not finish the founding")
	}
	set, err := alice.ListConflicts(ctx, "default")
	if err != nil || len(set.Conflicts) != 1 {
		t.Fatalf("conflicts where the workspace now is = %+v, %v", set, err)
	}
	if err := alice.ResolveConflicts(ctx, "default", set.Heads, []ConflictChoice{{Key: "KEY", Value: "bob"}}); err != nil {
		t.Fatal(err)
	}
	if got := listOK(t, alice); got["KEY"] != "bob" {
		t.Fatalf("alice reads %v", got)
	}
}
