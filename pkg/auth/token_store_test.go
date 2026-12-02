package auth

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/enbu-net/enbu/pkg/apperr"
	"github.com/enbu-net/enbu/pkg/keystore"
	"github.com/enbu-net/enbu/pkg/winbridge"
)

// memoryBackend is an in-memory OS keyring.
type memoryBackend map[string][]byte

func (m memoryBackend) Store(service, key string, b []byte) error {
	m[service+"/"+key] = append([]byte(nil), b...)
	return nil
}
func (m memoryBackend) Load(service, key string) ([]byte, error) {
	b, ok := m[service+"/"+key]
	if !ok {
		return nil, fs.ErrNotExist
	}
	return b, nil
}
func (m memoryBackend) Delete(service, key string) error {
	if _, ok := m[service+"/"+key]; !ok {
		return fs.ErrNotExist
	}
	delete(m, service+"/"+key)
	return nil
}

// stubBackend replaces tokenBackend with an in-memory store for the duration of the test.
func stubBackend(t *testing.T) {
	t.Helper()
	t.Setenv("GITHUB_TOKEN", "")
	t.Setenv("ENBU_AUTH_BACKEND", "keyring")
	originalRouting := winbridge.InWSL
	winbridge.InWSL = func() bool { return false }
	t.Cleanup(func() { winbridge.InWSL = originalRouting })
	origDir := authStoreDir
	dir := filepath.Join(t.TempDir(), "github-auth")
	authStoreDir = func() string { return dir }
	t.Cleanup(func() { authStoreDir = origDir })
	orig := tokenBackend
	tokenBackend = memoryBackend{}
	t.Cleanup(func() { tokenBackend = orig })
	useDataDir(t, t.TempDir())
}

// testAccounts is what the helpers below act on. Tests in this package run
// one at a time: they replace the process-wide credential store.
var testAccounts Accounts

// useDataDir makes dir the data directory that records the account in use.
func useDataDir(t *testing.T, dir string) {
	t.Helper()
	orig := testAccounts
	testAccounts = Accounts{DataDir: dir}
	t.Cleanup(func() { testAccounts = orig })
}

func saveToken(token *StoredToken) error               { return testAccounts.Save(token) }
func loadToken() (*StoredToken, error)                 { return testAccounts.Load() }
func deleteAccount(login string) error                 { return testAccounts.Delete(login) }
func switchAccount(login string) (*StoredToken, error) { return testAccounts.Switch(login) }
func listAccounts() ([]string, string, error)          { return testAccounts.List() }

// A locked keyring is reported with its own code on every token operation.
func TestTokenStoreReportsALockedKeyring(t *testing.T) { //nolint:paralleltest // replaces the credential store globals and sets environment variables
	stubBackend(t)
	tokenBackend = &errorBackend{err: fmt.Errorf("%w: test", keystore.ErrLocked)}
	if _, err := loadToken(); !apperr.Is(err, apperr.CodeKeyringLocked) {
		t.Fatalf("LoadToken = %v", err)
	}
	if err := saveToken(&StoredToken{AccessToken: "t", Username: "u", UserID: 1}); !apperr.Is(err, apperr.CodeKeyringLocked) {
		t.Fatalf("SaveToken = %v", err)
	}
	if err := deleteAccount(""); !apperr.Is(err, apperr.CodeKeyringLocked) {
		t.Fatalf("DeleteToken = %v", err)
	}
}

func TestTokenStoreRoundTrip(t *testing.T) { //nolint:paralleltest // replaces the credential store globals and sets environment variables
	stubBackend(t)

	want := &StoredToken{AccessToken: "token", Username: "octo", UserID: 123}
	if err := saveToken(want); err != nil {
		t.Fatalf("SaveToken: %v", err)
	}
	got, err := loadToken()
	if err != nil || *got != *want {
		t.Fatalf("LoadToken = %#v, %v", got, err)
	}

	renamed := &StoredToken{AccessToken: "new-token", Username: "renamed-octo", UserID: want.UserID}
	if err := saveToken(renamed); err != nil {
		t.Fatalf("SaveToken after rename: %v", err)
	}
	got, err = loadToken()
	if err != nil || *got != *renamed {
		t.Fatalf("LoadToken after rename = %#v, %v", got, err)
	}

	if err := deleteAccount(""); err != nil {
		t.Fatalf("DeleteToken: %v", err)
	}
	if _, err := loadToken(); err == nil {
		t.Fatal("LoadToken succeeded after deletion")
	}
}

func TestTokenStoreSaveErrorPropagated(t *testing.T) { //nolint:paralleltest // replaces the credential store globals and sets environment variables
	stubBackend(t)
	orig := tokenBackend
	tokenBackend = &errorBackend{err: errors.New("disk full")}
	t.Cleanup(func() { tokenBackend = orig })

	err := saveToken(&StoredToken{AccessToken: "token", Username: "octo", UserID: 123})
	if err == nil {
		t.Fatal("expected error from SaveToken, got nil")
	}
}

func TestGitHubTokenIsEphemeral(t *testing.T) {
	stubBackend(t)
	t.Setenv("GITHUB_TOKEN", "ci-token")
	t.Setenv("GITHUB_ACTOR", "ci-user")
	token, err := loadToken()
	if err != nil || token.AccessToken != "ci-token" || token.Username != "ci-user" {
		t.Fatalf("LoadToken = %#v, %v", token, err)
	}
	// Env token must NOT be persisted in the backend.
	if _, err := tokenBackend.Load(tokenKeyringService, tokenKeyringAccount); !errors.Is(err, fs.ErrNotExist) {
		t.Fatal("GITHUB_TOKEN was persisted in backend")
	}
}

func TestDeleteTokenRemovesStoredToken(t *testing.T) { //nolint:paralleltest // replaces the credential store globals and sets environment variables
	stubBackend(t)
	if err := saveToken(&StoredToken{AccessToken: "token", Username: "octo", UserID: 123}); err != nil {
		t.Fatalf("SaveToken: %v", err)
	}
	if err := deleteAccount(""); err != nil {
		t.Fatalf("DeleteToken: %v", err)
	}
	if _, err := tokenBackend.Load(tokenKeyringService, tokenKeyringAccount); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("token still stored: %v", err)
	}
	if err := deleteAccount(""); err != nil {
		t.Fatalf("DeleteToken without a token: %v", err)
	}
}

// errorBackend is a Backend that always returns the given error.
type errorBackend struct{ err error }

func (e *errorBackend) Store(_, _ string, _ []byte) error { return e.err }
func (e *errorBackend) Load(_, _ string) ([]byte, error)  { return nil, e.err }
func (e *errorBackend) Delete(_, _ string) error          { return e.err }

func TestSigningInAddsAnAccountAndUsesIt(t *testing.T) { //nolint:paralleltest // replaces the credential store globals and sets environment variables
	stubBackend(t)
	work := &StoredToken{AccessToken: "work-token", Username: "octo-work", UserID: 1}
	home := &StoredToken{AccessToken: "home-token", Username: "octo", UserID: 2}
	for _, token := range []*StoredToken{work, home} {
		if err := saveToken(token); err != nil {
			t.Fatalf("saveToken(%s): %v", token.Username, err)
		}
	}
	logins, current, err := listAccounts()
	if err != nil || !reflect.DeepEqual(logins, []string{"octo-work", "octo"}) || current != "octo" {
		t.Fatalf("Accounts = %v, %q, %v", logins, current, err)
	}

	if _, err := switchAccount("OCTO-WORK"); err != nil {
		t.Fatalf("SwitchAccount: %v", err)
	}
	if got, err := loadToken(); err != nil || *got != *work {
		t.Fatalf("LoadToken after switch = %#v, %v", got, err)
	}
	if _, err := switchAccount("nobody"); !apperr.Is(err, apperr.CodeInvalidArgument) {
		t.Fatalf("SwitchAccount to an unknown login = %v", err)
	}

	// Signing in again replaces the token, keeps one entry, and uses it.
	again := &StoredToken{AccessToken: "home-token-2", Username: "octo", UserID: 2}
	if err := saveToken(again); err != nil {
		t.Fatalf("SaveToken again: %v", err)
	}
	if logins, current, _ := listAccounts(); !reflect.DeepEqual(logins, []string{"octo-work", "octo"}) || current != "octo" {
		t.Fatalf("Accounts after signing in again = %v, %q", logins, current)
	}
	if got, err := loadToken(); err != nil || *got != *again {
		t.Fatalf("LoadToken after signing in again = %#v, %v", got, err)
	}
}

func TestSigningOutFallsBackToTheLatestAccount(t *testing.T) { //nolint:paralleltest // replaces the credential store globals and sets environment variables
	stubBackend(t)
	for i, login := range []string{"a", "b", "c"} {
		if err := saveToken(&StoredToken{AccessToken: "t-" + login, Username: login, UserID: int64(i + 1)}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := switchAccount("a"); err != nil {
		t.Fatal(err)
	}
	if err := deleteAccount("b"); err != nil {
		t.Fatalf("deleteAccount(b): %v", err)
	}
	if logins, current, _ := listAccounts(); !reflect.DeepEqual(logins, []string{"a", "c"}) || current != "a" {
		t.Fatalf("Accounts after signing out of another account = %v, %q", logins, current)
	}
	if err := deleteAccount(""); err != nil {
		t.Fatalf("DeleteToken: %v", err)
	}
	if logins, current, _ := listAccounts(); !reflect.DeepEqual(logins, []string{"c"}) || current != "c" {
		t.Fatalf("Accounts after signing out of the one in use = %v, %q", logins, current)
	}
	if err := deleteAccount("a"); !apperr.Is(err, apperr.CodeInvalidArgument) {
		t.Fatalf("DeleteAccount of an account not signed in = %v", err)
	}
}

// Each data directory chooses its own account from the one keyring, so two
// people can try a workspace on one computer.
func TestEachDataDirectoryChoosesItsAccount(t *testing.T) { //nolint:paralleltest // replaces the credential store globals and sets environment variables
	stubBackend(t)
	first, second := t.TempDir(), t.TempDir()
	useDataDir(t, first)
	if err := saveToken(&StoredToken{AccessToken: "ta", Username: "alice", UserID: 1}); err != nil {
		t.Fatal(err)
	}
	useDataDir(t, second)
	if err := saveToken(&StoredToken{AccessToken: "tb", Username: "bob", UserID: 2}); err != nil {
		t.Fatal(err)
	}
	useDataDir(t, first)
	if got, err := loadToken(); err != nil || got.Username != "alice" {
		t.Fatalf("LoadToken in the first data directory = %#v, %v", got, err)
	}
	useDataDir(t, second)
	if got, err := loadToken(); err != nil || got.Username != "bob" {
		t.Fatalf("LoadToken in the second data directory = %#v, %v", got, err)
	}

	// A data directory that chose nothing, or holds a damaged choice, uses the latest sign-in.
	third := t.TempDir()
	useDataDir(t, third)
	if err := os.WriteFile(filepath.Join(third, "github-account.json"), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got, err := loadToken(); err != nil || got.Username != "bob" {
		t.Fatalf("LoadToken with a damaged choice = %#v, %v", got, err)
	}
	if _, err := switchAccount("alice"); err != nil {
		t.Fatal(err)
	}

}

func TestInvalidKeyringEntryRequiresReset(t *testing.T) { //nolint:paralleltest // replaces the credential store globals and sets environment variables
	stubBackend(t)
	if err := tokenBackend.Store(tokenKeyringService, tokenKeyringAccount, []byte(`{"unexpected":"data"}`)); err != nil {
		t.Fatal(err)
	}
	if _, err := loadToken(); err == nil {
		t.Fatal("loaded invalid keyring data")
	}
	token := &StoredToken{AccessToken: "new", Username: "octo", UserID: 1}
	if err := saveToken(token); err == nil {
		t.Fatal("overwrote invalid keyring data")
	}
	if err := ResetCredentials(); err != nil {
		t.Fatal(err)
	}
	if err := saveToken(token); err != nil {
		t.Fatal(err)
	}
}

func TestAFailedSignInChangesNothing(t *testing.T) { //nolint:paralleltest // replaces the credential store globals and sets environment variables
	stubBackend(t)
	work := &StoredToken{AccessToken: "w", Username: "work", UserID: 1}
	home := &StoredToken{AccessToken: "h", Username: "home", UserID: 2}
	for _, tok := range []*StoredToken{work, home} {
		if err := saveToken(tok); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := switchAccount("work"); err != nil {
		t.Fatal(err)
	}

	// The keyring refuses the new token.
	stored := tokenBackend
	tokenBackend = &readOnlyBackend{Backend: stored}
	if err := saveToken(&StoredToken{AccessToken: "n", Username: "new", UserID: 3}); err == nil {
		t.Fatal("SaveToken succeeded with a read-only keyring")
	}
	tokenBackend = stored
	if logins, current, err := listAccounts(); err != nil || len(logins) != 2 || current != "work" {
		t.Fatalf("after a failed keyring write: %v %q %v", logins, current, err)
	}

	// The data directory cannot record the choice.
	useDataDir(t, filepath.Join(writeFile(t), "dir"))
	if err := saveToken(&StoredToken{AccessToken: "n", Username: "new", UserID: 3}); err == nil {
		t.Fatal("SaveToken succeeded without a data directory")
	}
	if logins, _, err := listAccounts(); err != nil || len(logins) != 2 {
		t.Fatalf("after a failed choice: %v %v", logins, err)
	}
}

// readOnlyBackend reads from Backend and refuses every write.
type readOnlyBackend struct{ keystore.Backend }

func (readOnlyBackend) Store(_, _ string, _ []byte) error { return errors.New("read only") }

// writeFile returns a regular file, beneath which no directory can be made.
func writeFile(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(path, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestBridgeLogoutRequiresAnExplicitAccount(t *testing.T) { //nolint:paralleltest // replaces winbridge.InWSL
	previous := winbridge.InWSL
	t.Cleanup(func() { winbridge.InWSL = previous })
	winbridge.InWSL = func() bool { return true }
	if err := deleteAccount(""); !apperr.Is(err, apperr.CodeInvalidArgument) {
		t.Fatalf("unqualified bridge logout: %v", err)
	}
}

// Accounts without a data directory never write the selection into the
// working directory.
func TestAccountsWithoutDataDirSelectNothing(t *testing.T) {
	stubBackend(t)
	useDataDir(t, "")
	t.Chdir(t.TempDir())
	if err := saveToken(&StoredToken{AccessToken: "t", Username: "u", UserID: 1}); err == nil {
		t.Fatal("saved an account without a data directory")
	}
	if _, err := os.Stat("github-account.json"); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("selection written to the working directory: %v", err)
	}
}

// A store written by a build that still migrated legacy keyring accounts
// carries fields this build no longer knows; it reads as invalid, and the
// person recovers with `enbu auth reset --yes`.
func TestOlderStoreFieldsAreRejected(t *testing.T) {
	t.Parallel()
	for _, data := range []string{
		`{"accounts":[],"migration":"complete"}`,
		`{"accounts":[],"legacy_digest":"abc"}`,
	} {
		var stored storedAccounts
		if err := decodeStrict([]byte(data), &stored); err == nil {
			t.Fatalf("decodeStrict(%s) accepted removed fields", data)
		}
	}
	var stored storedAccounts
	if err := decodeStrict([]byte(`{"accounts":[]}`), &stored); err != nil {
		t.Fatalf("decodeStrict rejected a current store: %v", err)
	}
}
