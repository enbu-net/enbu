package app

import (
	"testing"

	"github.com/enbu-net/enbu/pkg/wsp"
)

func TestReadmittedObserverKeepsStateAcceptedInNewEpoch(t *testing.T) {
	t.Parallel()
	alice := newAlice(t)
	bob := approved(t, alice)
	carol := approved(t, alice)
	bobsEntry := principalOf(t, bob)
	carolsEntry := principalOf(t, carol)
	before, err := carol.openSession(bg)
	if err != nil {
		t.Fatal(err)
	}
	oldControl := before.head.Digest
	before.Close()
	changeControl(t, alice, func(c *wsp.Control) {
		c.RemovePrincipal(bobsEntry.ID)
	})
	changeControl(t, alice, func(c *wsp.Control) { admitEntry(c, bobsEntry, "admin") })
	current, err := alice.openSession(bg)
	if err != nil {
		t.Fatal(err)
	}
	read, err := current.readResource(bg, current.resource("default"), nil, false)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := encryptForTest(current, current.resource("default"), map[string]string{"KEY": "v1", "CAROL": "accepted after readmission"})
	if err != nil {
		t.Fatal(err)
	}
	publishRevision(t, alice.Storage, carol, current.workspace, current.resource("default"), oldControl, raw, read.parents()...)
	current.Close()
	if got := listOK(t, bob); got["CAROL"] != "accepted after readmission" {
		t.Fatalf("readmitted observer: %v", got)
	}
	// Simulate a fresh process using the persisted acceptance epoch.
	restarted := *bob
	bob = &restarted
	if err := bob.RemoveMember(bg, string(carolsEntry.ID)); err != nil {
		t.Fatal(err)
	}
	for _, observer := range []*App{alice, bob} {
		if got := listOK(t, observer); got["CAROL"] != "accepted after readmission" {
			t.Fatalf("takeover lost accepted value: %v", got)
		}
	}
}
