package identity

import (
	"testing"

	"github.com/enbu-net/enbu/pkg/clock"
	"github.com/enbu-net/enbu/pkg/keystore"
)

func TestManagerPassesClockToKeyStores(t *testing.T) {
	t.Parallel()
	c := clock.NewFake()
	m := New(c, t.TempDir(), "")
	if m.Vault.(*keystore.KeyringBackend).Clock != c {
		t.Fatal("keyring received another clock")
	}
}
