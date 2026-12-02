package keystore

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"sync"
	"testing"

	"github.com/zalando/go-keyring"
)

// mockKeyring replaces go-keyring's provider with its in-memory mock once, so
// the tests that use it can run in parallel on distinct keys.
var mockKeyring = sync.OnceFunc(keyring.MockInit)

// stubbed is a keyring backend whose OS keyring check, which would otherwise
// talk to the real Secret Service, answers err.
func stubbed(err error) *KeyringBackend {
	return &KeyringBackend{probe: func(context.Context) error { return err }}
}

func TestKeyringBackendDeleteMissing(t *testing.T) {
	t.Parallel()
	mockKeyring()
	backend := stubbed(nil)

	err := backend.Delete("svc", "missing")

	if !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("Delete() error = %v, want fs.ErrNotExist", err)
	}
}

// A locked keyring fails every operation with ErrLocked before go-keyring
// could wait on an unlock prompt, on Linux where that prompt can hang.
func TestKeyringBackendRefusesALockedKeyring(t *testing.T) {
	t.Parallel()
	if !checkBeforeUse {
		t.Skip("only Linux checks the keyring before each operation")
	}
	mockKeyring()
	b := stubbed(fmt.Errorf("%w: test", ErrLocked))
	if err := b.Store("svc", "k", []byte("v")); !errors.Is(err, ErrLocked) {
		t.Fatalf("Store = %v, want ErrLocked", err)
	}
	if _, err := b.Load("svc", "k"); !errors.Is(err, ErrLocked) {
		t.Fatalf("Load = %v, want ErrLocked", err)
	}
	if err := b.Delete("svc", "k"); !errors.Is(err, ErrLocked) {
		t.Fatalf("Delete = %v, want ErrLocked", err)
	}
	if err := b.Probe(context.Background()); !errors.Is(err, ErrLocked) {
		t.Fatalf("Probe = %v, want ErrLocked", err)
	}
}

// New is always the OS keyring, even when the keyring is missing: there is
// no plaintext file to fall back to.
func TestNewIsTheOSKeyring(t *testing.T) {
	t.Parallel()
	b, ok := New().(*KeyringBackend)
	if !ok {
		t.Fatalf("New() = %T, want *KeyringBackend", New())
	}
	b.probe = stubbed(fmt.Errorf("%w: test", ErrNoKeyring)).probe
	// Where nothing is probed first, Load reaches go-keyring's provider,
	// which the other tests replace with its mock: install it first.
	mockKeyring()
	if _, err := b.Load("svc", "k"); checkBeforeUse && !errors.Is(err, ErrNoKeyring) {
		t.Fatalf("Load without a keyring = %v", err)
	}
}

// The probe gives up when its context ends, even if the keyring never
// answers.
func TestProbeStopsAtTheTimeout(t *testing.T) {
	t.Parallel()
	b := &KeyringBackend{probe: func(ctx context.Context) error { <-ctx.Done(); return ctx.Err() }}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := b.Probe(ctx); err == nil {
		t.Fatal("Probe with an ended context succeeded")
	}
}
