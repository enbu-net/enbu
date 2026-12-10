package app

import (
	"bytes"
	"testing"

	"github.com/enbu-net/enbu/pkg/policy"
	"github.com/enbu-net/enbu/pkg/storage"
)

// Two concurrent Control changes each take the right to write from the author
// of one revision: an admin who sees dave's head over bob's removes bob while
// another, who saw only bob's, revokes dave. Dave's head is set aside, since
// the revocation did not vouch for it, and bob's revision beneath it stands
// in: the removal must have vouched for it too, or what bob wrote, which
// every device had read, would be lost.
func TestARemovalVouchesForTheRevisionBeneathAHeadAnotherChangeSetsAside(t *testing.T) {
	t.Parallel()
	alice := newAlice(t)
	carol := approved(t, alice)
	bob := approved(t, alice)
	dave := approved(t, alice)
	if err := alice.SetRole(bg, mustMember(t, alice, carol).DeviceID, adminRole, "", true); err != nil {
		t.Fatal(err)
	}
	bobID := mustMember(t, alice, bob).DeviceID
	daveID := mustMember(t, alice, dave).DeviceID
	if err := bob.EditVariable(bg, Env("default"), "", "KEY", "bob"); err != nil {
		t.Fatal(err)
	}
	if got := listOK(t, carol); got["KEY"] != "bob" {
		t.Fatalf("carol reads %v", got)
	}
	raceOnControl(carol, func() {
		if err := dave.AddVariable(bg, Env("default"), "", "OTHER", "dave"); err != nil {
			t.Error(err)
		}
		if err := alice.RemoveMember(bg, bobID); err != nil {
			t.Error(err)
		}
	})
	if err := carol.SetRole(bg, daveID, memberRole, "", false); err != nil {
		t.Fatal(err)
	}
	for name, who := range map[string]*App{"alice": alice, "carol": carol} {
		if got := listOK(t, who); got["KEY"] != "bob" || got["OTHER"] != "" {
			t.Fatalf("after both changes %s reads %v", name, got)
		}
	}
}

// One change takes the right to write from two writers whose revisions sit
// one on the other, while another admin, who saw only the lower one, takes
// it from the upper writer alone. The upper revision is set aside, as the
// second change did not vouch for it; the lower one stands in, vouched for by
// the first change through the revision it listed above it. The first admin
// cannot read the environment, so no rewrite of its own takes the revisions
// over.
func TestATakeoverVouchesForTheHistoryBeneathTheRevisionItLists(t *testing.T) {
	t.Parallel()
	alice, bob, dev := restrictedDev(t)
	carol := approved(t, alice)
	dave := approved(t, alice)
	erin := approved(t, alice)
	bobID := mustMember(t, alice, bob).DeviceID
	carolID := mustMember(t, alice, carol).DeviceID
	daveID := mustMember(t, alice, dave).DeviceID
	erinID := mustMember(t, alice, erin).DeviceID
	for _, r := range []struct{ id, role, env string }{
		{bobID, "editor", "dev"}, {daveID, "editor", "dev"}, {carolID, adminRole, ""}, {carolID, "viewer", "dev"}, {erinID, adminRole, ""},
	} {
		if err := alice.SetRole(bg, r.id, r.role, r.env, true); err != nil {
			t.Fatal(err)
		}
	}
	if err := bob.EditVariable(bg, Env("dev"), "", "K", "bob"); err != nil {
		t.Fatal(err)
	}
	if got, err := carol.ListVariables(bg, "dev", ""); err != nil || got["K"] != "bob" {
		t.Fatalf("carol reads %v, %v", got, err)
	}
	adminEditors := bytes.Replace(policy.DefaultSource(),
		[]byte(`writers(env) := env_role("editor", env.id) if restricted(env)`),
		[]byte(`writers(env) := env_role("editor", env.id) & admins if restricted(env)`), 1)
	if bytes.Equal(adminEditors, policy.DefaultSource()) {
		t.Fatal("the default policy changed; update the test")
	}
	raceOnControl(carol, func() {
		if err := dave.AddVariable(bg, Env("dev"), "", "OTHER", "dave"); err != nil {
			t.Error(err)
		}
		if _, err := erin.SetPolicy(bg, adminEditors); err != nil {
			t.Error(err)
		}
	})
	if err := carol.SetRole(bg, daveID, "editor", "dev", false); err != nil {
		t.Fatal(err)
	}
	for name, who := range map[string]*App{"alice": alice, "carol": carol} {
		if got, err := who.ListVariables(bg, "dev", ""); err != nil || got["K"] != "bob" || got["OTHER"] != "" {
			t.Fatalf("after both changes %s reads %v, %v", name, got, err)
		}
	}
	// Compaction keeps the set-aside revision that vouches for bob's: the
	// second one deletes what the first removed.
	for range 2 {
		if _, err := alice.CompactHistory(bg, "dev", 2); err != nil {
			t.Fatal(err)
		}
	}
	for name, who := range map[string]*App{"alice": alice, "carol": carol} {
		if got, err := who.ListVariables(bg, "dev", ""); err != nil || got["K"] != "bob" || got["OTHER"] != "" {
			t.Fatalf("after compacting %s reads %v, %v", name, got, err)
		}
	}
	// Keeping only the head, the revision that vouched for it stays: the
	// record stands for the head only because it counted when listed.
	for range 2 {
		if _, err := alice.CompactHistory(bg, "dev", 1); err != nil {
			t.Fatal(err)
		}
	}
	if got, err := alice.ListVariables(bg, "dev", ""); err != nil || got["K"] != "bob" || got["OTHER"] != "" {
		t.Fatalf("after keeping only the head alice reads %v, %v", got, err)
	}
	s, err := alice.openSession(bg)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	left, err := alice.Storage.Discover(bg, storage.KindState, storage.StateScope(s.workspace, dev))
	if err != nil {
		t.Fatal(err)
	}
	if len(left) != 2 {
		t.Fatalf("storage holds %d revisions, want the head and the revision that vouched for it", len(left))
	}
}
