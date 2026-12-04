package app

import (
	"errors"
	"testing"

	"github.com/enbu-net/enbu/pkg/apperr"
	"github.com/enbu-net/enbu/pkg/config"
)

// The founder alone reads the environments nobody restricted; giving up the
// member role would leave them unreadable for good.
func TestAChangeLeavingNoReaderIsRefused(t *testing.T) {
	t.Parallel()
	alice := newAlice(t)
	if err := alice.AddVariable(bg, Env("default"), "", "K", "v1"); err != nil {
		t.Fatal(err)
	}
	self := mustMember(t, alice, alice).DeviceID
	err := alice.SetRole(bg, self, "member", "", false)
	if !apperr.Is(err, apperr.CodeNoReaderLeft) {
		t.Fatalf("dropping the last reader: %v, want no_reader_left", err)
	}
	if e, ok := errors.AsType[*apperr.Error](err); !ok || e.Params()["name"] != "default" {
		t.Fatalf("the refusal %+v does not name default", err)
	}
	if !hasRole(mustMember(t, alice, alice), "member", "") {
		t.Fatal("the refused change was published")
	}
	// Once someone else reads them, the founder may stop.
	bob := approved(t, alice)
	if err := alice.SetRole(bg, self, "member", "", false); err != nil {
		t.Fatal(err)
	}
	if got, err := readAs(t, bob, config.ResourcePrefix+config.DefaultEnvironment); err != nil || got["K"] != "v1" {
		t.Fatalf("bob reads %v, %v", got, err)
	}
}

// A restricted environment keeps its last editor until someone else may
// read it.
func TestTheLastReaderOfARestrictedEnvironmentStays(t *testing.T) {
	t.Parallel()
	alice, bob, dev := restrictedDev(t)
	self := mustMember(t, alice, alice).DeviceID
	if err := alice.SetRole(bg, self, "editor", "dev", false); !apperr.Is(err, apperr.CodeNoReaderLeft) {
		t.Fatalf("dropping the only editor: %v, want no_reader_left", err)
	}
	bobID := mustMember(t, alice, bob).DeviceID
	if err := alice.SetRole(bg, bobID, "viewer", "dev", true); err != nil {
		t.Fatal(err)
	}
	if err := alice.SetRole(bg, self, "editor", "dev", false); err != nil {
		t.Fatal(err)
	}
	if err := alice.RemoveMember(bg, bobID); !apperr.Is(err, apperr.CodeNoReaderLeft) {
		t.Fatalf("removing the only viewer: %v, want no_reader_left", err)
	}
	if _, err := readAs(t, bob, dev); err != nil {
		t.Fatalf("the viewer lost access: %v", err)
	}
}
