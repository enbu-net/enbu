//go:build fixture && desktopflow

package main

import (
	"context"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"

	"github.com/enbu-net/enbu/app"
	"github.com/enbu-net/enbu/desktop"
	"github.com/enbu-net/enbu/desktop/rpc"
	"github.com/enbu-net/enbu/pkg/auth"
	"github.com/enbu-net/enbu/pkg/clock"
	"github.com/enbu-net/enbu/pkg/identity"
)

// This test-only Desktop flow fixture persists only generated test vault
// entries in its private temp directory, so an actual process can restart.
// It never contacts an OS keyring or loads a user's credentials.
type fixtureVault struct{ dir string }

func (v fixtureVault) path(service, key string) string {
	return filepath.Join(v.dir, hex.EncodeToString([]byte(service+"\x00"+key)))
}
func (v fixtureVault) Probe(context.Context) error { return nil }
func (v fixtureVault) Store(service, key string, b []byte) error {
	if err := os.MkdirAll(v.dir, 0700); err != nil {
		return err
	}
	return os.WriteFile(v.path(service, key), b, 0600)
}
func (v fixtureVault) Load(service, key string) ([]byte, error) {
	return os.ReadFile(v.path(service, key))
}
func (v fixtureVault) Delete(service, key string) error { return os.Remove(v.path(service, key)) }
func main() {
	if len(os.Args) != 2 {
		panic(errors.New("fixture requires its own profile directory"))
	}
	home := os.Args[1]
	c := clock.New()
	a := app.New(c, home, nil)
	a.TokenProvider = nil
	// GetAuthStatus lists saved accounts even with a nil TokenProvider.
	// Never let this test reach the developer's OS keyring, TPM, or WSL bridge.
	a.Accounts.Store = &auth.CredentialStore{
		Mode:    "keyring",
		Dir:     filepath.Join(home, "fixture-accounts"),
		Keyring: fixtureVault{filepath.Join(home, "fixture-account-vault")},
	}
	a.Identities = &identity.Manager{Dir: filepath.Join(home, "identities"), Mode: identity.ModeKeyring, Vault: fixtureVault{filepath.Join(home, "fixture-vault")}, Clock: c}
	s := rpc.NewServer(desktop.NewService(a))
	if err := s.Serve(context.Background(), os.Stdin, os.Stdout); err != nil {
		panic(err)
	}
}
