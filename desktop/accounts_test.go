package desktop

import (
	"errors"
	"testing"

	"github.com/enbu-net/enbu/pkg/apperr"
	"github.com/enbu-net/enbu/pkg/config"
)

// memoryAccounts is an accountStore of the given logins.
type memoryAccounts struct {
	logins  []string
	current string
}

func (m *memoryAccounts) Accounts() ([]string, string, error) { return m.logins, m.current, nil }

func (m *memoryAccounts) index(login string) int {
	for i, l := range m.logins {
		if l == login {
			return i
		}
	}
	return -1
}

func (m *memoryAccounts) Switch(login string) error {
	if m.index(login) < 0 {
		return apperr.New(apperr.CodeInvalidArgument, "not signed in", nil)
	}
	m.current = login
	return nil
}

func (m *memoryAccounts) Delete(login string) error {
	if login == "" {
		login = m.current
	}
	i := m.index(login)
	if i < 0 {
		return apperr.New(apperr.CodeInvalidArgument, "not signed in", nil)
	}
	m.logins = append(m.logins[:i:i], m.logins[i+1:]...)
	if m.current == login {
		m.current = ""
	}
	return nil
}

func TestTheDesktopListsSwitchesAndSignsOutOfAccounts(t *testing.T) {
	t.Parallel()
	s := NewService(newTestApp(t))
	store := &memoryAccounts{logins: []string{"work", "home"}, current: "home"}
	s.accounts = store

	status, err := s.GetAuthStatus()
	if err != nil {
		t.Fatal(err)
	}
	if len(status.Accounts) != 2 || status.Accounts[0] != "work" || status.Accounts[1] != "home" {
		t.Fatalf("GetAuthStatus = %+v", status)
	}
	if err := s.SwitchAccount("work"); err != nil || store.current != "work" {
		t.Fatalf("SwitchAccount = %v, current %q", err, store.current)
	}
	if err := s.SwitchAccount("nobody"); !apperr.Is(err, apperr.CodeInvalidArgument) {
		t.Fatalf("SwitchAccount(unknown) = %v, want invalid_argument", err)
	}
	if err := s.Logout("home"); err != nil || len(store.logins) != 1 || store.current != "work" {
		t.Fatalf("Logout(home) = %v, store %+v", err, store)
	}
	if err := s.Logout(""); err != nil || len(store.logins) != 0 {
		t.Fatalf("Logout() = %v, store %+v", err, store)
	}
}

// Signed out with no saved accounts, the status says so and lists none.
func TestAuthStatusSignedOutListsNoAccounts(t *testing.T) {
	t.Parallel()
	s := newTestService(t)
	if status, err := s.GetAuthStatus(); err != nil || status.Authenticated || status.Username != "" || len(status.Accounts) != 0 {
		t.Fatalf("status = %+v, %v", status, err)
	}
}

type lockedKeyring struct{}

func (lockedKeyring) LoadToken() (string, string, error) {
	return "", "", apperr.New(apperr.CodeKeyringLocked, "keyring locked", nil)
}

// A credential store that cannot be read is an error the screen can explain,
// not a user who has to sign in again.
func TestAuthStatusReportsAnUnreadableCredentialStore(t *testing.T) {
	t.Parallel()
	a := newTestApp(t)
	a.TokenProvider = lockedKeyring{}
	_, err := NewService(a).GetAuthStatus()
	if public, ok := errors.AsType[*Error](err); !ok || public.Payload().Code != apperr.CodeKeyringLocked {
		t.Fatalf("GetAuthStatus error = %v, want keyring_locked", err)
	}
}

// A workspace that needs no GitHub account opens whatever the credential
// store says.
func TestAuthStatusIgnoresCredentialsAWorkspaceDoesNotNeed(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	cfg := config.NewProject()
	cfg.Storage = "s3://bucket/prefix"
	cfg.ControlGenesis = "sha256:example"
	if err := config.SaveProjectTo(dir, cfg); err != nil {
		t.Fatal(err)
	}
	a := newTestApp(t)
	a.TokenProvider = lockedKeyring{}
	s := NewService(a)
	if _, err := s.SelectRepository(dir); err != nil {
		t.Fatal(err)
	}
	if status, err := s.GetAuthStatus(); err != nil || !status.WorkspaceConfigured || status.Authenticated {
		t.Fatalf("GetAuthStatus = %+v, %v", status, err)
	}
}
