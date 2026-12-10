//go:build fixture

package app

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/enbu-net/enbu/pkg/apperr"
	"github.com/enbu-net/enbu/pkg/storage"
	"github.com/enbu-net/enbu/pkg/wsp"
)

// A member's write that publishes into the old storage while an admin moves
// the workspace and another admin, who had not seen the move, forks the old
// Control: the member cannot join the fork, so it cannot follow and carry
// its revision, and devices already in the new storage do not see it. The
// write must not report success (spec/migrate.qnt, followersSeeAcked); it
// fails with storage_moved, and the revision arrives once an admin joins
// the fork and follows.
func TestAWriteRacingAMoveAndAStaleForkIsNotAcknowledged(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	oldURL, newURL := localStorageURL(t), localStorageURL(t)
	alice, carol := movingTeam(t, oldURL)
	bob := localDevice(t, alice)
	if _, err := bob.InitializeRepository(ctx, InitOptions{}); err != nil {
		t.Fatal(err)
	}
	ws, _ := bob.WorkspaceID()
	bobID := string(bob.selfDevice(ctx, ws))
	if err := alice.ApproveMember(ctx, bobID, ""); err != nil {
		t.Fatal(err)
	}
	if err := alice.SetRole(ctx, bobID, "admin", "", true); err != nil {
		t.Fatal(err)
	}
	stale, err := bob.openSession(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer stale.Close()
	hookOld(carol, oldURL, storage.KindState, func() {
		if err := alice.ChangeStorage(ctx, newURL); err != nil {
			t.Error(err)
		}
		if _, err := wsp.UpdateControl(ctx, stale.store, stale.view, stale.signer, func(c *wsp.Control) error {
			c.Policy = append(slices.Clone(c.Policy), "\n# bob\n"...)
			return nil
			// Publishing forks the Control, which UpdateControl reports.
		}); err != nil && !errors.Is(err, wsp.ErrControlFork) {
			t.Error(err)
		}
	})
	if err := carol.AddVariable(ctx, Env("default"), "", "LATE", "carol"); !apperr.Is(err, apperr.CodeStorageMoved) {
		t.Fatalf("a write alice cannot read yet: %v", err)
	}
	if got := listOK(t, alice); got["LATE"] != "" {
		t.Fatalf("alice reads %v before the fork is joined", got)
	}
	if _, err := bob.ListMembers(ctx); err != nil {
		t.Fatal(err)
	}
	if got := listOK(t, alice); got["LATE"] != "carol" {
		t.Fatalf("after bob joined and followed, alice reads %v", got)
	}
}
