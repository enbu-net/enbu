//go:build linux && cgo

package auth

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"testing"

	"github.com/enbu-net/enbu/pkg/apperr"
	"github.com/enbu-net/enbu/pkg/identity"
	"github.com/google/go-tpm-tools/simulator"
	"github.com/google/go-tpm/tpm2/transport"
)

type simulatorConn struct {
	inner transport.TPM
	mu    sync.Mutex
}

func (c *simulatorConn) Send(command []byte) ([]byte, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.inner.Send(command)
}
func (*simulatorConn) Close() error { return nil }

type forbiddenKeyring struct{}

func (forbiddenKeyring) Load(string, string) ([]byte, error) { panic("called legacy keyring") }
func (forbiddenKeyring) Store(string, string, []byte) error  { panic("called legacy keyring") }
func (forbiddenKeyring) Delete(string, string) error         { panic("called legacy keyring") }

func useSimulatorTPM(t *testing.T, f *accountsFixture) *simulator.Simulator {
	t.Helper()
	sim, err := simulator.Get()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = sim.Close() })
	conn := &simulatorConn{inner: transport.FromReadWriter(sim)}
	f.store.tpm = func() tpmKeys {
		return &identity.TPMBackend{Device: "reference simulator", Open: func() (transport.TPMCloser, error) {
			return conn, nil
		}}
	}
	return sim
}

func TestTPMCredentialsLifecycleAndIntegrity(t *testing.T) { //nolint:paralleltest // its subtests damage one store file in turn
	f := stubBackend(t)
	f.store.Mode = "auto"
	sim := useSimulatorTPM(t, f)
	f.store.Keyring = forbiddenKeyring{}
	dir := f.store.Dir
	path := filepath.Join(dir, storeFile)
	if d := f.store.Diagnose(); d.Backend != "tpm" || d.State != "available" || d.SignedIn {
		t.Fatalf("initial diagnosis = %+v", d)
	}
	if _, err := os.Stat(dir); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("diagnosis created credential state: %v", err)
	}
	first := testAccount(1)
	if err := f.saveToken(first); err != nil {
		t.Fatal(err)
	}
	if err := sim.Reset(); err != nil {
		t.Fatal(err)
	}
	if got, err := f.loadToken(); err != nil || *got != *first {
		t.Fatalf("TPM reload after restart failed: %v", err)
	}
	f.useDataDir(t.TempDir())
	if err := f.saveToken(testAccount(2)); err != nil {
		t.Fatal(err)
	}
	if logins, current, err := f.listAccounts(); err != nil || !slices.Equal(logins, []string{"account-1", "account-2"}) || current != "account-2" {
		t.Fatalf("accounts = %v, %q, %v", logins, current, err)
	}
	f.useDataDir(t.TempDir())
	if _, err := f.switchAccount("ACCOUNT-1"); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(data, []byte(first.AccessToken)) || bytes.Contains(data, []byte(first.Username)) {
		t.Fatal("TPM file contains plaintext account data")
	}
	for _, tt := range []struct {
		name   string
		change func(*tokenEnvelope)
	}{
		{"ciphertext", func(e *tokenEnvelope) { e.Sealed[len(e.Sealed)-1] ^= 1 }},
		{"key blob", func(e *tokenEnvelope) { e.Metadata.Key.Private[len(e.Metadata.Key.Private)-1] ^= 1 }},
		{"object name", func(e *tokenEnvelope) { e.Metadata.Key.Name[0] ^= 1 }},
		{"version", func(e *tokenEnvelope) { e.Metadata.Version++ }},
		{"version 1 (HKDF-SHA256)", func(e *tokenEnvelope) { e.Metadata.Version = 1 }},
		{"purpose", func(e *tokenEnvelope) { e.Metadata.Purpose = "wrong" }},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var e tokenEnvelope
			if err := json.Unmarshal(data, &e); err != nil {
				t.Fatal(err)
			}
			tt.change(&e)
			changed, err := json.Marshal(e)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, changed, 0o600); err != nil {
				t.Fatal(err)
			}
			if _, err := f.loadToken(); !errors.Is(err, errCorruptStore) {
				t.Fatalf("tampered credential load = %v", err)
			}
			if err := f.saveToken(testAccount(3)); !errors.Is(err, errCorruptStore) {
				t.Fatalf("write replaced a damaged TPM store: %v", err)
			}
		})
	}
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := sim.ManufactureReset(); err != nil {
		t.Fatal(err)
	}
	if _, err := f.loadToken(); !errors.Is(err, identity.ErrTPMParentChanged) {
		t.Fatalf("credential load from cleared TPM = %v", err)
	}
	if d := f.store.Diagnose(); d.State != "tpm_changed" {
		t.Fatalf("diagnosis after clear = %+v", d)
	}
	if err := f.store.Reset(); err != nil {
		t.Fatal(err)
	}
	if err := f.saveToken(first); err != nil {
		t.Fatal(err)
	}
	if err := f.deleteAccount(""); err != nil {
		t.Fatal(err)
	}
	if d := f.store.Diagnose(); d.State != "available" || d.SignedIn {
		t.Fatalf("empty store diagnosis = %+v", d)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if _, err := f.loadToken(); !errors.Is(err, errCorruptStore) {
		t.Fatalf("missing file did not retain the TPM binding: %v", err)
	}
}

func TestTPMCredentialsThroughBridge(t *testing.T) {
	t.Parallel()
	f := stubBackend(t)
	f.store.Mode = "auto"
	useSimulatorTPM(t, f)
	f.env["GITHUB_TOKEN"] = "external-token"
	f.store.Keyring = forbiddenKeyring{}
	c := pipeAuthBridge(t, f)
	if err := c.GitHubAuth(context.Background(), "save", accountRequest{Token: testAccount(1)}, nil); err != nil {
		t.Fatal(err)
	}
	var result accountResult
	if err := c.GitHubAuth(context.Background(), "load", accountRequest{}, &result); err != nil ||
		result.Token == nil || *result.Token != *testAccount(1) {
		t.Fatalf("remote account incorrect: %v", err)
	}
	var d CredentialDiagnosis
	if err := c.GitHubAuth(context.Background(), "diagnose", struct{}{}, &d); err != nil || d.Backend != "tpm" {
		t.Fatalf("remote TPM diagnosis = %+v, %v", d, err)
	}
	if err := c.GitHubAuth(context.Background(), "delete", accountRequest{}, nil); err != nil {
		t.Fatal(err)
	}
	if err := c.GitHubAuth(context.Background(), "load", accountRequest{}, nil); !apperr.Is(err, apperr.CodeNotAuthenticated) {
		t.Fatalf("empty remote TPM store = %v", err)
	}
	if got, err := f.loadToken(); err != nil || got.AccessToken != "external-token" {
		t.Fatalf("local environment token was unavailable: %v", err)
	}
}

func TestTPMCredentialsConcurrentAccounts(t *testing.T) {
	t.Parallel()
	f := stubBackend(t)
	f.store.Mode = "auto"
	useSimulatorTPM(t, f)
	f.store.Keyring = forbiddenKeyring{}
	if err := f.saveToken(testAccount(1)); err != nil {
		t.Fatal(err)
	}
	operations := []func() error{
		func() error { return f.saveToken(testAccount(2)) },
		func() error { return f.saveToken(testAccount(3)) },
		func() error { return f.deleteAccount("account-1") },
	}
	var group sync.WaitGroup
	for _, op := range operations {
		group.Go(func() {
			if err := op(); err != nil {
				t.Error(err)
			}
		})
	}
	group.Wait()
	logins, _, err := f.listAccounts()
	slices.Sort(logins)
	if err != nil || !slices.Equal(logins, []string{"account-2", "account-3"}) {
		t.Fatalf("concurrent credential updates = %v, %v", logins, err)
	}
}

func TestTPMCredentialsRejectSymlink(t *testing.T) {
	t.Parallel()
	f := stubBackend(t)
	f.store.Mode = "auto"
	useSimulatorTPM(t, f)
	dir := f.store.Dir
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(t.TempDir(), "target")
	if err := os.WriteFile(target, []byte("keep"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, filepath.Join(dir, storeFile)); err != nil {
		t.Fatal(err)
	}
	for _, op := range []func() error{func() error { return f.saveToken(testAccount(1)) }, ResetCredentials} {
		if err := op(); err == nil {
			t.Fatal("operation followed a symbolic link")
		}
	}
	got, err := os.ReadFile(target)
	if err != nil || string(got) != "keep" {
		t.Fatalf("symlink target changed: %v", err)
	}
	if d := f.store.Diagnose(); d.State == "available" {
		t.Fatal("diagnosis accepted a symbolic link")
	}
}
