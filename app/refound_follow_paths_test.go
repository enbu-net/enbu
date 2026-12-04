//go:build fixture

package app

import (
	"context"
	"sync/atomic"
	"testing"

	"github.com/enbu-net/enbu/pkg/apperr"
	"github.com/enbu-net/enbu/pkg/config"
	"github.com/enbu-net/enbu/pkg/identity"
	"github.com/enbu-net/enbu/pkg/signing"
)

// countingKeys counts the signing keys it loaded and not yet closed.
type countingKeys struct {
	IdentityStore
	open atomic.Int64
}

func (k *countingKeys) Load(ctx context.Context, workspaceID string) (*identity.Device, error) {
	d, err := k.IdentityStore.Load(ctx, workspaceID)
	if err != nil {
		return nil, err
	}
	k.open.Add(1)
	d.Signer = &countedSigner{Signer: d.Signer, open: &k.open}
	return d, nil
}

type countedSigner struct {
	signing.Signer
	open *atomic.Int64
}

func (s *countedSigner) Close() error {
	s.open.Add(-1)
	return s.Signer.Close()
}

// An admin the policy does not let read the implicit default, which has no
// revision yet, founds the workspace again and keeps working there.
func TestAnAdminWhoReadsNothingFoundsAgain(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	url := localStorageURL(t)
	alice := localDevice(t, nil)
	if _, err := alice.InitializeRepository(ctx, InitOptions{Storage: &url}); err != nil {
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
	if err := alice.SetRole(ctx, string(alice.selfDevice(ctx, ws)), memberRole, "", false); err != nil {
		t.Fatal(err)
	}
	result, err := alice.RefoundWorkspace(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	if storageOf(t, alice) != result.Storage {
		t.Fatal("alice did not move")
	}
	if _, err := alice.ListJoinRequests(ctx); err != nil {
		t.Fatalf("alice after founding again: %v", err)
	}
}

// A join request moves only with the device that signed it, so one an admin
// rejected where the workspace now is does not come back from the old storage.
func TestARejectedRequestStaysRejectedAfterFoundingAgain(t *testing.T) {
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
	if requests, err := alice.ListJoinRequests(ctx); err != nil || len(requests) != 0 {
		t.Fatalf("requests before carol followed = %+v, %v", requests, err)
	}
	if _, err := carol.ListEnvironments(ctx); !apperr.Is(err, apperr.CodeNotMember) {
		t.Fatalf("carol before approval: %v", err)
	}
	ws, _ := carol.WorkspaceID()
	if n, err := alice.RejectJoinRequest(ctx, string(carol.selfDevice(ctx, ws))); err != nil || n != 1 {
		t.Fatalf("rejected %d: %v", n, err)
	}
	if _, err := carol.ListEnvironments(ctx); !apperr.Is(err, apperr.CodeNotMember) {
		t.Fatalf("carol after rejection: %v", err)
	}
	if requests, err := alice.ListJoinRequests(ctx); err != nil || len(requests) != 0 {
		t.Fatalf("requests after rejection = %+v, %v", requests, err)
	}
}

// A checkout left two foundings behind catches up through both, though this
// device already trusts the last one.
func TestACheckoutTwoFoundingsBehindCatchesUp(t *testing.T) {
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
	for range 2 {
		if _, err := alice.RefoundWorkspace(ctx, ""); err != nil {
			t.Fatal(err)
		}
		if _, err := bob.ListVariables(ctx, "ops", ""); err != nil {
			t.Fatal(err)
		}
	}
	got, err := other.ListVariables(ctx, "ops", "")
	if err != nil || got["OPS"] != "secret" {
		t.Fatalf("the other checkout reads ops %v, %v", got, err)
	}
	if storageOf(t, other) != storageOf(t, bob) {
		t.Fatal("the other checkout did not catch up")
	}
}

// Listing conflicts follows a successor like any other operation when no
// conflict stops the move.
func TestListingConflictsFollowsAFounding(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	alice, bob, _ := refoundPair(t)
	result, err := alice.RefoundWorkspace(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := bob.ListConflicts(ctx, "ops"); err != nil {
		t.Fatal(err)
	}
	if storageOf(t, bob) != result.Storage {
		t.Fatal("listing conflicts did not follow")
	}
}

// An admin removed after the new genesis was written, though it reads
// nothing, is not named into the new workspace.
func TestNamingASuccessorRefusesARemovedAdmin(t *testing.T) {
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
	if err := alice.SetRole(ctx, carolID, "admin", "", true); err != nil {
		t.Fatal(err)
	}
	if err := alice.SetRole(ctx, carolID, memberRole, "", false); err != nil {
		t.Fatal(err)
	}
	successor, err := alice.foundSuccessor(ctx, localStorageURL(t))
	if err != nil {
		t.Fatal(err)
	}
	if err := alice.RemoveMember(ctx, carolID); err != nil {
		t.Fatal(err)
	}
	if err := alice.nameSuccessor(ctx, successor); !apperr.Is(err, apperr.CodeConflict) {
		t.Fatalf("naming a genesis that lists a removed admin: %v", err)
	}
}

// A checkout two foundings behind carries nothing into the workspace this
// device already left: a request rejected there stays rejected.
func TestACheckoutBehindDoesNotBringBackARejectedRequest(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	alice, _, _ := refoundPair(t)
	carol := localDevice(t, alice)
	if _, err := carol.InitializeRepository(ctx, InitOptions{}); err != nil {
		t.Fatal(err)
	}
	stale := &App{RepositoryDir: t.TempDir(), Identities: carol.Identities, DataDir: carol.DataDir}
	cfg, err := carol.loadProject()
	if err != nil {
		t.Fatal(err)
	}
	if err := config.SaveProjectTo(stale.RepositoryDir, cfg); err != nil {
		t.Fatal(err)
	}
	first, err := alice.RefoundWorkspace(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := carol.ListEnvironments(ctx); !apperr.Is(err, apperr.CodeNotMember) {
		t.Fatalf("carol before approval: %v", err)
	}
	ws, _ := carol.WorkspaceID()
	if n, err := alice.RejectJoinRequest(ctx, string(carol.selfDevice(ctx, ws))); err != nil || n != 1 {
		t.Fatalf("rejected %d: %v", n, err)
	}
	if _, err := alice.RefoundWorkspace(ctx, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := carol.ListEnvironments(ctx); !apperr.Is(err, apperr.CodeNotMember) {
		t.Fatalf("carol after the second founding: %v", err)
	}
	if _, err := stale.ListEnvironments(ctx); !apperr.Is(err, apperr.CodeNotMember) {
		t.Fatalf("the stale checkout: %v", err)
	}
	if storageOf(t, stale) != storageOf(t, alice) {
		t.Fatal("the stale checkout did not catch up")
	}
	if requests, err := alice.ListJoinRequests(ctx); err != nil || len(requests) != 0 {
		t.Fatalf("requests after the stale checkout caught up = %+v, %v", requests, err)
	}
	b := *cfg
	b.Storage = first.Storage
	left, err := alice.openStorage(&b)
	if err != nil {
		t.Fatal(err)
	}
	if refs, err := left.DiscoverRequests(ctx); err != nil || len(refs) != 0 {
		t.Fatalf("requests in the workspace left behind = %v, %v", refs, err)
	}
}

// A conflict written into the old workspace after this device moved on does
// not keep a checkout two foundings behind from catching up: it carries
// nothing into the workspace it already left.
func TestALateConflictDoesNotStopACheckoutCatchingUp(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	alice, bob, _ := refoundPair(t)
	cfg, err := bob.loadProject()
	if err != nil {
		t.Fatal(err)
	}
	checkout := func(dataDir string) *App {
		a := &App{RepositoryDir: t.TempDir(), Identities: bob.Identities, DataDir: dataDir}
		if err := config.SaveProjectTo(a.RepositoryDir, cfg); err != nil {
			t.Fatal(err)
		}
		return a
	}
	stale := checkout(bob.DataDir)
	for range 2 {
		if _, err := alice.RefoundWorkspace(ctx, ""); err != nil {
			t.Fatal(err)
		}
		if _, err := bob.ListVariables(ctx, "ops", ""); err != nil {
			t.Fatal(err)
		}
	}
	// Two writers still pointed at the old storage race on ops there.
	one, two := checkout(t.TempDir()), checkout(t.TempDir())
	for _, w := range []*App{one, two} {
		if w.Storage, err = w.openStorage(cfg); err != nil {
			t.Fatal(err)
		}
	}
	raceOnPublish(one, func() {
		if err := two.EditVariable(ctx, Env("ops"), "", "OPS", "two"); err != nil {
			t.Error(err)
		}
	})
	if err := one.EditVariable(ctx, Env("ops"), "", "OPS", "one"); err != nil {
		t.Fatal(err)
	}
	if set, err := two.ListConflicts(ctx, "ops"); err != nil || len(set.Conflicts) != 1 {
		t.Fatalf("conflicts in the old ops = %+v, %v", set, err)
	}
	got, err := stale.ListVariables(ctx, "ops", "")
	if err != nil || got["OPS"] != "secret" {
		t.Fatalf("the stale checkout reads ops %v, %v", got, err)
	}
	if storageOf(t, stale) != storageOf(t, bob) {
		t.Fatal("the stale checkout did not catch up")
	}
}
