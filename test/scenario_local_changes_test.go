//go:build scenario

package test

import (
	"testing"

	"github.com/enbu-net/enbu/pkg/apperr"
)

// Pulling over a file edited on this device must say which file holds the
// edit, from the CLI and from the desktop app, and leave the edit in place.
func TestScenarioPullKeepsUnsentEdits(t *testing.T) {
	t.Parallel()
	alice := startWorkspace(t)
	alice.publish(".env", []byte("A=1\n"))
	alice.write(".env", []byte("A=local\n"))
	for _, args := range [][]string{{"pull"}, {"pull", ".env"}} {
		_, err := alice.invoke(args...)
		if !apperr.Is(err, apperr.CodeLocalChanges) {
			t.Fatalf("%v = %v, want %s", args, err, apperr.CodeLocalChanges)
		}
		if got := apperr.PayloadOf(err).Params["path"]; got != ".env" {
			t.Fatalf("%v path = %q, want .env", args, got)
		}
	}
	art, _ := alice.version()
	loc, err := alice.a.ArtifactLocation()
	if err != nil {
		t.Fatal(err)
	}
	if err := alice.a.CheckoutArtifactPath(t.Context(), loc, art, ".env"); !apperr.Is(err, apperr.CodeLocalChanges) {
		t.Fatalf("CheckoutArtifactPath() = %v, want %s", err, apperr.CodeLocalChanges)
	}
	alice.check(".env", []byte("A=local\n"))
}
