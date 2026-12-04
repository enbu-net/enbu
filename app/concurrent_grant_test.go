package app

import (
	"errors"
	"testing"

	"github.com/enbu-net/enbu/pkg/config"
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
		c.Envs = append(c.Envs, wsp.Env{Resource: config.ResourcePrefix + "another"})
		return nil
	}); err != nil && !errors.Is(err, wsp.ErrControlFork) {
		t.Fatalf("the other session's change: %v", err)
	}
	for name, who := range map[string]*App{"alice": alice, "bob": bob} {
		if got, err := who.ListVariables(bg, "dev", ""); err != nil || got["K"] != "bob" {
			t.Fatalf("after the join %s reads %v, %v", name, got, err)
		}
	}
}
