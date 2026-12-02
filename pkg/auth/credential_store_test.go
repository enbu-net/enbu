package auth

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"os"
	"path/filepath"
	"testing"

	"github.com/enbu-net/enbu/pkg/apperr"
	"github.com/enbu-net/enbu/pkg/identity"
	"github.com/enbu-net/enbu/pkg/keystore"
	"github.com/enbu-net/enbu/pkg/winbridge"
)

type rejectedTPM struct{ reason error }

func (t rejectedTPM) ProbeECDH() error { return t.reason }
func (rejectedTPM) CreateECDH() ([]byte, identity.TPMObject, identity.HardwareKey, error) {
	panic("unexpected TPM key creation")
}
func (rejectedTPM) LoadECDH([]byte, identity.TPMObject) (identity.HardwareKey, error) {
	panic("unexpected TPM key load")
}

func TestCredentialBackendPolicy(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		name, mode, wantState string
		probe, ring           error
		tpmKnown              bool
	}{
		{name: "missing TPM", probe: fs.ErrNotExist, wantState: "available"},
		{name: "unsupported TPM", probe: identity.ErrTPMUnsupported, wantState: "available"},
		{name: "missing keyring", probe: fs.ErrNotExist, ring: keystore.ErrNoKeyring, wantState: "keyring_missing"},
		{name: "locked keyring", probe: fs.ErrNotExist, ring: keystore.ErrLocked, wantState: "keyring_locked"},
		{name: "permissions", probe: fs.ErrPermission, wantState: "tpm_permission_denied"},
		{name: "transport", probe: errors.New("device I/O failure"), wantState: "unavailable"},
		{name: "missing saved TPM", probe: fs.ErrNotExist, tpmKnown: true, wantState: "tpm_absent"},
		{name: "keyring conflict", mode: "keyring", tpmKnown: true, wantState: "configuration_conflict"},
		{name: "hardware required", mode: "hardware", probe: fs.ErrNotExist, wantState: "tpm_absent"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			dir := filepath.Join(t.TempDir(), "github-auth")
			if err := os.Mkdir(dir, 0o700); err != nil {
				t.Fatal(err)
			}
			mode := tt.mode
			if mode == "" {
				mode = "auto"
			}
			s := credentialStores{
				mode: mode, path: filepath.Join(dir, storeFile),
				tpm: rejectedTPM{reason: tt.probe}, ring: keyringStore{backend: memoryBackend{}},
			}
			if tt.ring != nil {
				s.ring.backend = &errorBackend{err: tt.ring}
			}
			if tt.tpmKnown {
				if err := markBackend(dir, tpmSelectionFile); err != nil {
					t.Fatal(err)
				}
			}
			d := s.diagnose()
			if d.State != tt.wantState {
				t.Fatalf("diagnosis = %+v, want state %s", d, tt.wantState)
			}
			if tt.wantState == "available" && d.Backend != "keyring" {
				t.Fatalf("diagnosis = %+v, want keyring", d)
			}
		})
	}
}

func TestCredentialErrorDistinguishesTPMAndStoreFailures(t *testing.T) {
	t.Parallel()
	if !apperr.Is(classifyTPMLoad(fs.ErrPermission), apperr.CodeAuthTPMAccessDenied) {
		t.Fatal("TPM permission error was not classified")
	}
	if err := authStoreError(fs.ErrPermission); apperr.Is(err, apperr.CodeAuthTPMAccessDenied) {
		t.Fatal("filesystem or keyring permission error was classified as TPM access")
	}
	transportErr := errors.New("TPM transport failed")
	if err := classifyTPMLoad(transportErr); !errors.Is(err, transportErr) || errors.Is(err, errCorruptStore) {
		t.Fatal("transport error was classified as corrupted data")
	}
}

func TestEnvironmentTokenIgnoresUnavailableTPM(t *testing.T) {
	stubBackend(t)
	t.Setenv("ENBU_AUTH_BACKEND", "auto")
	t.Setenv("GITHUB_TOKEN", "environment-credential")
	t.Setenv("GITHUB_ACTOR", "environment-user")
	original := systemTPM
	systemTPM = func() tpmKeys { return rejectedTPM{reason: fs.ErrPermission} }
	t.Cleanup(func() { systemTPM = original })
	token, err := loadToken()
	if err != nil || token.Username != "environment-user" {
		t.Fatalf("environment authentication failed: %v", err)
	}
	if err := saveToken(testAccount(1)); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(authStoreDir()); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("environment created persistent state: %v", err)
	}
	d := DiagnoseCredentials()
	if !d.Environment || d.State != "tpm_permission_denied" {
		t.Fatalf("diagnosis = %+v", d)
	}
}

func testAccount(id int64) *StoredToken {
	return &StoredToken{
		UserID: id, Username: fmt.Sprintf("account-%d", id),
		AccessToken: fmt.Sprintf("test-sensitive-credential-%d", id),
	}
}

func pipeAuthBridge(t *testing.T) *winbridge.Client {
	t.Helper()
	client, server := net.Pipe()
	stopped := make(chan error, 1)
	go func() {
		defer func() { _ = server.Close() }()
		s := winbridge.Server{Version: "test", GitHubAuth: ServeGitHubAuth}
		stopped <- s.Serve(t.Context(), server, server)
	}()
	c := &winbridge.Client{Dial: func(context.Context) (*winbridge.Conn, error) {
		return &winbridge.Conn{R: client, W: client, Close: func() error { _ = client.Close(); return <-stopped }}, nil
	}}
	t.Cleanup(func() { _ = c.Close(); _ = client.Close() })
	return c
}

func TestGitHubCredentialBridgeAccountOperations(t *testing.T) { //nolint:paralleltest // replaces the credential store globals and sets environment variables
	stubBackend(t)
	c := pipeAuthBridge(t)
	for id := int64(1); id <= 2; id++ {
		if err := c.GitHubAuth(context.Background(), "save", accountRequest{Token: testAccount(id)}, nil); err != nil {
			t.Fatal(err)
		}
	}
	var d CredentialDiagnosis
	if err := c.GitHubAuth(context.Background(), "diagnose", struct{}{}, &d); err != nil || d.Backend != "keyring" || !d.SignedIn {
		t.Fatalf("remote diagnosis = %+v, %v", d, err)
	}
	var result accountResult
	if err := c.GitHubAuth(context.Background(), "list", accountRequest{Active: 1}, &result); err != nil || result.Current != "account-1" || result.Token != nil || len(result.Logins) != 2 {
		t.Fatalf("remote accounts incorrect: %v", err)
	}
	if err := c.GitHubAuth(context.Background(), "switch", accountRequest{Login: "account-2"}, &result); err != nil ||
		result.Token == nil || *result.Token != *testAccount(2) {
		t.Fatalf("remote switch incorrect: %v", err)
	}
	if err := c.GitHubAuth(context.Background(), "delete", accountRequest{Active: 1}, nil); err != nil {
		t.Fatal(err)
	}
	if err := c.GitHubAuth(context.Background(), "reset", struct{}{}, nil); err != nil {
		t.Fatal(err)
	}
	if err := c.GitHubAuth(context.Background(), "load", accountRequest{}, nil); !apperr.Is(err, apperr.CodeNotAuthenticated) {
		t.Fatalf("remote load after reset = %v", err)
	}
	if err := c.GitHubAuth(context.Background(), "save", map[string]string{"path": "arbitrary"}, nil); err == nil {
		t.Fatal("the bridge accepted a filesystem path")
	}
	if err := c.GitHubAuth(context.Background(), "keyring.load", map[string]string{"service": "enbu"}, nil); err == nil {
		t.Fatal("the bridge accepted a keyring entry")
	}
}

func TestExplicitResetToKeyringDiscardsKeyringAndTPMBinding(t *testing.T) { //nolint:paralleltest // replaces the credential store globals and sets environment variables
	stubBackend(t)
	dir := authStoreDir()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := markBackend(dir, tpmSelectionFile); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, storeFile)
	if err := os.WriteFile(path, []byte("unreadable TPM data"), 0o600); err != nil {
		t.Fatal(err)
	}
	writeKeyring(t, localStores().ring, testAccount(1))
	if _, err := loadToken(); !apperr.Is(err, apperr.CodeAuthBackendConflict) {
		t.Fatalf("explicit mode did not reject the saved TPM binding: %v", err)
	}
	if err := ResetCredentials(); err != nil {
		t.Fatal(err)
	}
	if _, err := loadToken(); !apperr.Is(err, apperr.CodeNotAuthenticated) {
		t.Fatalf("reset reopened keyring credentials: %v", err)
	}
	if err := saveToken(testAccount(2)); err != nil {
		t.Fatalf("sign in after choosing keyring: %v", err)
	}
}

// writeKeyring saves accounts in the keyring entry.
func writeKeyring(t *testing.T, ring keyringStore, accounts ...*StoredToken) {
	t.Helper()
	var stored storedAccounts
	for _, account := range accounts {
		stored.Accounts = append(stored.Accounts, *account)
	}
	data, err := json.Marshal(stored)
	if err != nil {
		t.Fatal(err)
	}
	if err := ring.backend.Store(tokenKeyringService, tokenKeyringAccount, data); err != nil {
		t.Fatal(err)
	}
}
