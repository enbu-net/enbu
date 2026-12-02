package app

import (
	"maps"
	"slices"
	"testing"

	"github.com/enbu-net/enbu/pkg/apperr"
	"github.com/enbu-net/enbu/pkg/protocol"
	"github.com/enbu-net/enbu/pkg/signing"
	"github.com/enbu-net/enbu/pkg/wsp"
)

// requireCurrentKey fails unless resource has one key head, wrapped for
// exactly the devices the current policy lets read it by a current member,
// and none of the excluded devices can open it.
func requireCurrentKey(t *testing.T, a *App, resource string, excluded ...signing.DeviceID) *wsp.VerifiedKeys {
	t.Helper()
	s, err := a.openSession(bg)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if err := s.loadBundles(bg, resource); err != nil {
		t.Fatal(err)
	}
	heads := s.keyHeads(resource)
	if len(heads) != 1 {
		t.Fatalf("%s has %d key heads", resource, len(heads))
	}
	readers, err := s.readers(resource)
	if err != nil {
		t.Fatal(err)
	}
	h := heads[0]
	in, err := s.keyInput(bg, resource, readers, false)
	if err != nil {
		t.Fatal(err)
	}
	wrapped, _ := protocol.EffectiveReaders(in.Bundles, h.Digest.String())
	if !slices.Equal(wrapped, in.Readers) || !wsp.KeysAuthorIsCurrent(s.view, s.head, h) {
		t.Fatalf("the key of %s is wrapped for %v, not the current readers %v", resource, wrapped, in.Readers)
	}
	for _, d := range excluded {
		if slices.Contains(wrapped, string(d)) {
			t.Fatalf("the key of %s is still wrapped for %s", resource, d)
		}
	}
	return h
}

// restrictedDev makes alice's restricted environment dev, holding K, and bob,
// a plain member who cannot read it.
func restrictedDev(t *testing.T) (alice, bob *App, dev string) {
	t.Helper()
	alice = newAlice(t)
	bob = approved(t, alice)
	dev = addEnvironmentOn(t, alice, "dev")
	if err := alice.AddVariable(bg, Env("dev"), "", "K", "v1"); err != nil {
		t.Fatal(err)
	}
	if err := alice.RestrictEnvironment(bg, "dev", true); err != nil {
		t.Fatal(err)
	}
	return alice, bob, dev
}

func TestAViewerReadsButCannotWrite(t *testing.T) {
	t.Parallel()
	alice, bob, dev := restrictedDev(t)
	bobID := signing.DeviceID(mustMember(t, alice, bob).DeviceID)
	requireCurrentKey(t, alice, dev, bobID)
	if _, err := readAs(t, bob, dev); !apperr.Is(err, apperr.CodeAccessDenied) {
		t.Fatalf("a member reads a restricted environment: %v", err)
	}
	// Its name is not listed either, only that there is one.
	s, err := bob.openCatalog(bg)
	if err != nil {
		t.Fatal(err)
	}
	if _, listed := s.cfg.Environments["dev"]; listed || s.hiddenEnvironments != 1 {
		t.Fatalf("bob sees %v and %d hidden", s.cfg.EnvironmentNames(), s.hiddenEnvironments)
	}
	s.Close()
	if c, err := bob.EnvironmentCatalog(bg); err != nil || c.Hidden != 1 || slices.ContainsFunc(c.Environments, func(e EnvInfo) bool { return e.Name == "dev" }) {
		t.Fatalf("bob's catalog %+v, %v", c, err)
	}
	if w, err := bob.ReadWorkspace(bg); err != nil || w.HiddenEnvironments != 1 {
		t.Fatalf("bob's workspace hides %d, %v", w.HiddenEnvironments, err)
	}
	if err := alice.SetRole(bg, string(bobID), "viewer", "dev", true); err != nil {
		t.Fatal(err)
	}
	// Granting wraps the key for bob; nothing is written again.
	before := len(revisionsOf(t, alice, "dev"))
	if got, err := readAs(t, bob, dev); err != nil || got["K"] != "v1" {
		t.Fatalf("the viewer reads %v, %v", got, err)
	}
	if err := bob.AddVariable(bg, Env("dev"), "", "K", "bob"); !apperr.Is(err, apperr.CodeAccessDenied) {
		t.Fatalf("a viewer wrote: %v", err)
	}
	if c, err := bob.EnvironmentCatalog(bg); err != nil || c.Hidden != 0 {
		t.Fatalf("the viewer's catalog %+v, %v", c, err)
	}
	if after := len(revisionsOf(t, alice, "dev")); after != before {
		t.Fatalf("revisions %d -> %d", before, after)
	}
}

// A revision a device without env.write signed is set aside, even when it
// reaches storage directly.
func TestARevisionFromAViewerIsSetAside(t *testing.T) {
	t.Parallel()
	alice, bob, dev := restrictedDev(t)
	bobID := mustMember(t, alice, bob).DeviceID
	if err := alice.SetRole(bg, bobID, "viewer", "dev", true); err != nil {
		t.Fatal(err)
	}
	bs, err := bob.openSession(bg)
	if err != nil {
		t.Fatal(err)
	}
	read, err := bs.readResource(bg, dev, false)
	if err != nil {
		t.Fatal(err)
	}
	secrets := maps.Clone(read.content)
	secrets["K"] = "planted"
	// writeState refuses, so publish through the lower layer.
	if _, err := bs.publishState(bg, dev, secrets, read.parents()); err != nil {
		t.Fatal(err)
	}
	bs.Close()
	got, err := readAs(t, alice, dev)
	if err != nil || got["K"] != "v1" {
		t.Fatalf("alice reads %v, %v", got, err)
	}
}

func TestARevokedViewerCannotReadNewValues(t *testing.T) {
	t.Parallel()
	alice, bob, dev := restrictedDev(t)
	bobID := mustMember(t, alice, bob).DeviceID
	if err := alice.SetRole(bg, bobID, "viewer", "dev", true); err != nil {
		t.Fatal(err)
	}
	if got, err := readAs(t, bob, dev); err != nil || got["K"] != "v1" {
		t.Fatalf("the viewer reads %v, %v", got, err)
	}
	if err := alice.SetRole(bg, bobID, "viewer", "dev", false); err != nil {
		t.Fatal(err)
	}
	requireCurrentKey(t, alice, dev, signing.DeviceID(bobID))
	if err := alice.EditVariable(bg, Env("dev"), "", "K", "v2"); err != nil {
		t.Fatal(err)
	}
	if got, err := readAs(t, bob, dev); err == nil {
		t.Fatalf("a revoked viewer reads %v", got)
	}
}

// An admin who cannot read an environment still manages members: the
// environment is left to its readers instead of stopping the change.
func TestAnAdminWhoCannotReadIsNotBlocked(t *testing.T) {
	t.Parallel()
	alice, carol, dev := restrictedDev(t)
	carolID := mustMember(t, alice, carol).DeviceID
	if err := alice.SetRole(bg, carolID, "admin", "", true); err != nil {
		t.Fatal(err)
	}
	before := requireCurrentKey(t, alice, dev)
	dave := newDevice(t, alice)
	// dave becomes a member of default, which carol reads, so carol's
	// signature is enough.
	if err := carol.ApproveMember(bg, requestJoin(t, dave).DeviceID, ""); err != nil {
		t.Fatal(err)
	}
	if after := requireCurrentKey(t, alice, dev); after.Digest != before.Digest {
		t.Fatal("a device that cannot read dev replaced its key")
	}
	if got := listOK(t, dave); got == nil {
		t.Fatal("dave reads nothing")
	}
	if _, err := readAs(t, dave, dev); err == nil {
		t.Fatal("dave reads a restricted environment")
	}
	if got, err := readAs(t, alice, dev); err != nil || got["K"] != "v1" {
		t.Fatalf("alice reads %v, %v", got, err)
	}
}

// A reader that may not write cannot take over a head whose author loses
// write access: readers would set its revision aside, and a writer that never
// accepted it would drop it. So a viewer admin may not remove that author;
// a writer of the environment can, and takes the head over.
func TestAViewerAdminRemovesTheHeadAuthor(t *testing.T) {
	t.Parallel()
	alice, bob, dev := restrictedDev(t)
	carol := approved(t, alice)
	bobID := mustMember(t, alice, bob).DeviceID
	carolID := mustMember(t, alice, carol).DeviceID
	if err := alice.SetRole(bg, bobID, "editor", "dev", true); err != nil {
		t.Fatal(err)
	}
	if err := alice.SetRole(bg, carolID, "admin", "", true); err != nil {
		t.Fatal(err)
	}
	if err := alice.SetRole(bg, carolID, "viewer", "dev", true); err != nil {
		t.Fatal(err)
	}
	if err := bob.EditVariable(bg, Env("dev"), "", "K", "bob"); err != nil {
		t.Fatal(err)
	}
	if got, err := carol.ListVariables(bg, "dev", ""); err != nil || got["K"] != "bob" {
		t.Fatalf("carol reads %v, %v", got, err)
	}
	// Carol may not write dev, so she cannot take bob's head over, but her
	// removal vouches for it: every reader keeps it until a writer does.
	if err := carol.RemoveMember(bg, bobID); err != nil {
		t.Fatalf("a viewer admin removing the head's author: %v", err)
	}
	for name, d := range map[string]*App{"alice": alice, "carol": carol} {
		if got, err := d.ListVariables(bg, "dev", ""); err != nil || got["K"] != "bob" {
			t.Fatalf("%s reads %v, %v", name, got, err)
		}
	}
	// The next writer takes it over and replaces the key bob held.
	if err := alice.EditVariable(bg, Env("dev"), "", "K", "alice"); err != nil {
		t.Fatal(err)
	}
	requireCurrentKey(t, alice, dev, signing.DeviceID(bobID))
	if got, err := carol.ListVariables(bg, "dev", ""); err != nil || got["K"] != "alice" {
		t.Fatalf("carol reads %v, %v", got, err)
	}
}

// Revoking env.write from the author of a head the admin has not read yet
// keeps that head: the admin accepts it before publishing the change, then
// takes it over.
func TestRevokingWriteKeepsTheAuthorsUnreadHead(t *testing.T) {
	t.Parallel()
	alice, bob, dev := restrictedDev(t)
	bobID := mustMember(t, alice, bob).DeviceID
	if err := alice.SetRole(bg, bobID, "editor", "dev", true); err != nil {
		t.Fatal(err)
	}
	if err := bob.EditVariable(bg, Env("dev"), "", "K", "bob"); err != nil {
		t.Fatal(err)
	}
	before := len(revisionsOf(t, alice, "dev"))
	if err := alice.SetRole(bg, bobID, "editor", "dev", false); err != nil {
		t.Fatal(err)
	}
	if after := len(revisionsOf(t, alice, "dev")); after != before+1 {
		t.Fatalf("the head was not taken over: %d -> %d revisions", before, after)
	}
	if got, err := alice.ListVariables(bg, "dev", ""); err != nil || got["K"] != "bob" {
		t.Fatalf("alice reads %v, %v", got, err)
	}
	requireCurrentKey(t, alice, dev, signing.DeviceID(bobID))
}
