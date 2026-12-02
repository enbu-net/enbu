package app

import (
	"slices"
	"testing"

	"github.com/enbu-net/enbu/pkg/apperr"
	"github.com/enbu-net/enbu/pkg/signing"
)

// exposedNames lists exposed values as "file" or "file:VARIABLE", each with
// the fingerprints of the devices that could read it.
func exposedNames(t *testing.T, a *App, env string) map[string][]string {
	t.Helper()
	values, err := a.ExposedValues(bg, env)
	if err != nil {
		t.Fatal(err)
	}
	out := map[string][]string{}
	for _, v := range values {
		name := v.File
		if v.Variable != "" {
			name += ":" + v.Variable
		}
		for _, d := range v.Devices {
			out[name] = append(out[name], d.Fingerprint)
		}
	}
	return out
}

func TestRemovingAMemberExposesWhatItRead(t *testing.T) {
	t.Parallel()
	alice := newAlice(t)
	if got := exposedNames(t, alice, "default"); len(got) != 0 {
		t.Fatalf("nobody lost access, yet %v", got)
	}
	bob := approved(t, alice)
	bobID := mustMember(t, alice, bob).DeviceID
	for k, v := range map[string]string{"A": "1", "B": "2"} {
		if err := alice.AddVariable(bg, Env("default"), "", k, v); err != nil {
			t.Fatal(err)
		}
	}
	if err := alice.AddFile(bg, Env("default"), "certs/ca.pem", []byte("ca")); err != nil {
		t.Fatal(err)
	}
	if err := alice.RemoveMember(bg, bobID); err != nil {
		t.Fatal(err)
	}
	fp := signing.DeviceID(bobID).Fingerprint()
	// newAlice holds KEY from the start.
	want := map[string][]string{".env:KEY": {fp}, ".env:A": {fp}, ".env:B": {fp}, "certs/ca.pem": {fp}}
	if got := exposedNames(t, alice, "default"); !mapsOfSlicesEqual(got, want) {
		t.Fatalf("exposed %v, want %v", got, want)
	}
	values, err := alice.ExposedValues(bg, "default")
	if err != nil || values[0].Devices[0].Member || values[0].Devices[0].DeviceID != bobID {
		t.Fatalf("the removed device is %+v, %v", values, err)
	}
	// A changed value is no longer exposed, and one added after the removal
	// never was.
	if err := alice.EditVariable(bg, Env("default"), "", "A", "rotated"); err != nil {
		t.Fatal(err)
	}
	if err := alice.AddVariable(bg, Env("default"), "", "C", "new"); err != nil {
		t.Fatal(err)
	}
	if err := alice.AddFile(bg, Env("default"), "certs/ca.pem", []byte("ca2")); err != nil {
		t.Fatal(err)
	}
	want = map[string][]string{".env:KEY": {fp}, ".env:B": {fp}}
	if got := exposedNames(t, alice, "default"); !mapsOfSlicesEqual(got, want) {
		t.Fatalf("after the changes exposed %v, want %v", got, want)
	}
	// Setting a value back to one bob read exposes it again.
	if err := alice.EditVariable(bg, Env("default"), "", "A", "1"); err != nil {
		t.Fatal(err)
	}
	if got := exposedNames(t, alice, "default"); len(got[".env:A"]) != 1 {
		t.Fatalf("a value bob read came back unnoticed: %v", got)
	}
}

// Restricting an environment exposes its values to the members who could
// read it until then, who stay members.
func TestLosingReadAccessExposesWhatWasRead(t *testing.T) {
	t.Parallel()
	alice := newAlice(t)
	bob := approved(t, alice)
	addEnvironmentOn(t, alice, "dev")
	if err := alice.AddVariable(bg, Env("dev"), "", "K", "v1"); err != nil {
		t.Fatal(err)
	}
	if err := alice.RestrictEnvironment(bg, "dev", true); err != nil {
		t.Fatal(err)
	}
	values, err := alice.ExposedValues(bg, "dev")
	if err != nil || len(values) != 1 || values[0].Variable != "K" || len(values[0].Devices) != 1 {
		t.Fatalf("exposed %+v, %v", values, err)
	}
	if d := values[0].Devices[0]; !d.Member || d.DeviceID != mustMember(t, alice, bob).DeviceID {
		t.Fatalf("exposed to %+v", d)
	}
	// Giving bob access again leaves nothing he may not read.
	if err := alice.SetRole(bg, values[0].Devices[0].DeviceID, "viewer", "dev", true); err != nil {
		t.Fatal(err)
	}
	if got := exposedNames(t, alice, "dev"); len(got) != 0 {
		t.Fatalf("a reader again, yet %v", got)
	}
	// Only someone who reads the environment can tell.
	if _, err := bob.ExposedValues(bg, "default"); err != nil {
		t.Fatal(err)
	}
	if err := alice.SetRole(bg, values[0].Devices[0].DeviceID, "viewer", "dev", false); err != nil {
		t.Fatal(err)
	}
	if _, err := bob.ExposedValues(bg, "dev"); !apperr.Is(err, apperr.CodeAccessDenied) && !apperr.Is(err, apperr.CodeEnvironmentMissing) {
		t.Fatalf("a non-reader asked: %v", err)
	}
}

func mapsOfSlicesEqual(a, b map[string][]string) bool {
	if len(a) != len(b) {
		return false
	}
	for k, v := range a {
		if !slices.Equal(v, b[k]) {
			return false
		}
	}
	return true
}

// While heads conflict, the list still works: each head's value is one a
// person may keep, so a head holding a value the removed device read is
// exposed.
func TestExposedValuesDuringAConflict(t *testing.T) {
	t.Parallel()
	alice, bob := sharedWorkspace(t)
	carol := approved(t, alice)
	carolID := mustMember(t, alice, carol).DeviceID
	for _, kv := range [][2]string{{"K", "x"}, {"B", "kept"}, {"K", "base"}} {
		if err := alice.AddVariable(bg, Env("default"), "", kv[0], kv[1]); err != nil && !apperr.Is(err, apperr.CodeVariableExists) {
			t.Fatal(err)
		}
		if err := alice.EditVariable(bg, Env("default"), "", kv[0], kv[1]); err != nil {
			t.Fatal(err)
		}
	}
	if err := alice.RemoveMember(bg, carolID); err != nil {
		t.Fatal(err)
	}
	raceOnPublish(alice, func() {
		if err := bob.EditVariable(bg, Env("default"), "", "K", "x"); err != nil {
			t.Error(err)
		}
	})
	if err := alice.EditVariable(bg, Env("default"), "", "K", "y"); err != nil {
		t.Fatal(err)
	}
	if set, err := alice.ListConflicts(bg, "default"); err != nil || set == nil || len(set.Conflicts) != 1 {
		t.Fatalf("conflicts = %+v, %v", set, err)
	}
	got := exposedNames(t, alice, "default")
	if len(got[".env:K"]) != 1 || len(got[".env:B"]) != 1 {
		t.Fatalf("during the conflict exposed %v", got)
	}
}

// A value is exposed wherever it now lives: a renamed variable or a copied
// file still holds what the removed device read.
func TestExposedValuesFollowTheValue(t *testing.T) {
	t.Parallel()
	alice := newAlice(t)
	bob := approved(t, alice)
	if err := alice.AddVariable(bg, Env("default"), "", "TOKEN_OLD", "secret"); err != nil {
		t.Fatal(err)
	}
	if err := alice.AddFile(bg, Env("default"), "a.pem", []byte("pem")); err != nil {
		t.Fatal(err)
	}
	if err := alice.RemoveMember(bg, mustMember(t, alice, bob).DeviceID); err != nil {
		t.Fatal(err)
	}
	if err := alice.DeleteVariable(bg, Env("default"), "", "TOKEN_OLD"); err != nil {
		t.Fatal(err)
	}
	if err := alice.AddVariable(bg, Env("default"), "", "TOKEN_NEW", "secret"); err != nil {
		t.Fatal(err)
	}
	if err := alice.AddFile(bg, Env("default"), "b.pem", []byte("pem")); err != nil {
		t.Fatal(err)
	}
	got := exposedNames(t, alice, "default")
	for _, name := range []string{".env:TOKEN_NEW", "a.pem", "b.pem"} {
		if len(got[name]) != 1 {
			t.Fatalf("%s not exposed: %v", name, got)
		}
	}
}
