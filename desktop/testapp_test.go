package desktop

import (
	"testing"

	"github.com/enbu-net/enbu/app"
	"github.com/enbu-net/enbu/app/apptest"
	"github.com/enbu-net/enbu/pkg/clock"
)

// newTestApp is an App with a data directory of its own, keys in memory and
// no GitHub account, so a test sees nothing of the process environment and
// runs beside the others.
func newTestApp(t *testing.T) *app.App {
	t.Helper()
	a := app.New(clock.New(), t.TempDir(), nil)
	a.Identities = &apptest.Identities{}
	a.TokenProvider = nil // signed out, whatever GITHUB_TOKEN or the keyring hold
	return a
}

// newTestService is a Service on newTestApp with no saved accounts.
func newTestService(t *testing.T) *Service {
	t.Helper()
	s := NewService(newTestApp(t))
	s.accounts = &memoryAccounts{}
	return s
}
