package app

import (
	"errors"
	"slices"
	"testing"

	"github.com/enbu-net/enbu/pkg/environment"
	"github.com/enbu-net/enbu/pkg/wsp"
)

// An admin gives bob the right to write dev and bob writes it, while the
// admin's other session, which has not seen that yet, changes something else.
// The other session's Control never let bob write dev, but it took nothing
// from him either: after the two join, what bob wrote stays.
func TestAWriteSurvivesAConcurrentChangeElsewhere(t *testing.T) {
	t.Parallel()
	alice, bob, _ := restrictedDev(t)
	bobID := mustMember(t, alice, bob).DeviceID
	behind, err := alice.openSession(bg)
	if err != nil {
		t.Fatal(err)
	}
	defer behind.Close()
	if err := alice.SetRole(bg, bobID, "editor", "dev", true); err != nil {
		t.Fatal(err)
	}
	if err := bob.EditVariable(bg, Env("dev"), "", "K", "bob"); err != nil {
		t.Fatal(err)
	}
	if _, err := wsp.UpdateControl(bg, behind.store, behind.view, behind.signer, func(c *wsp.Control) error {
		c.Envs = append(c.Envs, wsp.Env{Resource: environment.ResourcePrefix + "another"})
		return nil
	}); err != nil && !errors.Is(err, wsp.ErrControlFork) {
		t.Fatalf("the other session's change: %v", err)
	}
	// Alice first: she is the admin who joins the two.
	for _, who := range []struct {
		name string
		app  *App
	}{{"alice", alice}, {"bob", bob}} {
		if got, err := who.app.ListVariables(bg, "dev", ""); err != nil || got["K"] != "bob" {
			t.Fatalf("after the join %s reads %v, %v", who.name, got, err)
		}
	}
}

// Carol gives bob the right to write dev and bob writes it, while alice, who
// has not seen that, takes carol's admin role: the join discards carol's
// branch, bob may not write, and his revision is set aside. Giving bob the
// right later must not bring that revision back.
func TestAWriteOnADiscardedGrantStaysAsideAfterANewGrant(t *testing.T) {
	t.Parallel()
	alice, bob, _ := restrictedDev(t)
	carol := approved(t, alice)
	bobID, carolID := mustMember(t, alice, bob).DeviceID, mustMember(t, alice, carol).DeviceID
	for _, role := range []struct{ name, env string }{{"editor", "dev"}, {"admin", ""}} {
		if err := alice.SetRole(bg, carolID, role.name, role.env, true); err != nil {
			t.Fatal(err)
		}
	}
	behind, err := alice.openSession(bg)
	if err != nil {
		t.Fatal(err)
	}
	defer behind.Close()
	if err := carol.SetRole(bg, bobID, "editor", "dev", true); err != nil {
		t.Fatal(err)
	}
	if err := bob.EditVariable(bg, Env("dev"), "", "K", "bob"); err != nil {
		t.Fatal(err)
	}
	if _, err := wsp.UpdateControl(bg, behind.store, behind.view, behind.signer, func(c *wsp.Control) error {
		c.Bindings = slices.DeleteFunc(c.Bindings, func(b wsp.Binding) bool { return string(b.Device) == carolID && b.Role == "admin" })
		return nil
	}); err != nil && !errors.Is(err, wsp.ErrControlFork) {
		t.Fatalf("alice's change: %v", err)
	}
	read := func(when string) {
		t.Helper()
		if got, err := alice.ListVariables(bg, "dev", ""); err != nil || got["K"] != "v1" {
			t.Fatalf("%s alice reads %v, %v", when, got, err)
		}
	}
	read("after the join")
	if err := alice.SetRole(bg, bobID, "editor", "dev", true); err != nil {
		t.Fatal(err)
	}
	read("after the new grant")
}
