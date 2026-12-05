package app

import (
	"context"
	"io"
	"testing"

	"github.com/enbu-net/enbu/pkg/storage"
	"github.com/enbu-net/enbu/pkg/storage/storagetest"
	"github.com/enbu-net/enbu/pkg/wsp"
	"github.com/opencontainers/go-digest"
)

// A write whose first attempt published, and whose next attempt found the
// Control forked by two admins, still succeeds: readers merge what the first
// attempt published, and only an admin joins the fork.
func TestAWriteThatPublishedSurvivesAForkOnItsNextAttempt(t *testing.T) {
	t.Parallel()
	alice := newAlice(t)
	bob := approved(t, alice)
	if err := alice.SetRole(bg, mustMember(t, alice, bob).DeviceID, "admin", "", true); err != nil {
		t.Fatal(err)
	}
	eve := approved(t, alice)
	carol, dave := newDevice(t, alice), newDevice(t, alice)
	requestJoin(t, carol)
	requestJoin(t, dave)
	carolEntry, daveEntry := principalOf(t, carol), principalOf(t, dave)

	// fork has alice and bob each admit one device from the same head.
	fork := func() {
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
		listed, err := bs.listedRequests(bg, daveEntry.ID)
		if err != nil {
			t.Fatal(err)
		}
		daveEntry.Requests = listed
		_, _ = wsp.UpdateControl(bg, bs.store, bs.view, bs.signer, func(c *wsp.Control) error {
			admitEntry(c, daveEntry)
			return nil
		})
	}

	// The first attempt publishes while alice changes the members, so the
	// write starts over; the fork lands while the next attempt seals.
	published, forked := false, false
	eve.Storage = storagetest.Wrap(eve.Storage, storagetest.Hooks{
		Publish: func(ctx context.Context, next storage.Store, o storage.Object) error {
			err := next.Publish(ctx, o)
			if o.Kind == storage.KindState && !published {
				published = true
				if err := alice.SetRole(bg, mustMember(t, alice, eve).DeviceID, "admin", "", true); err != nil {
					t.Error(err)
				}
				if err := alice.SetRole(bg, mustMember(t, alice, eve).DeviceID, "admin", "", false); err != nil {
					t.Error(err)
				}
			}
			return err
		},
		OpenPayload: func(ctx context.Context, next storage.Store, kind storage.Kind, scope string, rev digest.Digest) (io.ReadCloser, error) {
			if kind == storage.KindKeys && published && !forked {
				forked = true
				fork()
			}
			return next.OpenPayload(ctx, kind, scope, rev)
		},
	})
	if err := eve.AddVariable(bg, Env("default"), "", "X", "y"); err != nil {
		t.Fatalf("write: %v", err)
	}
	if !forked {
		t.Fatal("the next attempt never read its key")
	}
	if err := alice.AddVariable(bg, Env("default"), "", "AFTER", "ok"); err != nil {
		t.Fatal(err)
	}
	if got := listOK(t, alice); got["X"] != "y" {
		t.Fatalf("after joining: %v", got)
	}
}
