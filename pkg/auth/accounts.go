package auth

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"

	"github.com/enbu-net/enbu/pkg/apperr"
	"github.com/enbu-net/enbu/pkg/fsutil"
)

// activeAccount names the account in use by its GitHub user ID, which stays
// the same when the account is renamed.
type activeAccount struct {
	UserID int64 `json:"user_id"`
}

// Accounts are the GitHub accounts as one data directory sees them: the
// credential store belongs to the OS user, and DataDir records which of its
// accounts is in use.
type Accounts struct {
	DataDir string
	// Store is the OS user's credential store; nil is SystemCredentials
	// with no environment.
	Store *CredentialStore
}

func (a Accounts) store() *CredentialStore {
	if a.Store == nil {
		return SystemCredentials(nil)
	}
	return a.Store
}

// Bridged reports whether the accounts live in Windows, handed over to
// enbu.exe from inside WSL.
func (a Accounts) Bridged() bool { return a.store().Bridge }

// activePath is where this data directory records the account in use.
func (a Accounts) activePath() string { return filepath.Join(a.DataDir, "github-account.json") }

// Save adds or replaces an account and makes it the account in use.
func (a Accounts) Save(token *StoredToken) error {
	if err := validateStoredToken(token); err != nil {
		return err
	}
	c := a.store()
	if c.envToken() != nil {
		return nil
	}
	if c.Bridge {
		return a.saveWithSelection(token.UserID, func() error {
			_, err := c.operation(opSave, accountRequest{Token: token})
			return err
		})
	}
	s := c.local()
	return s.withLock(func() error {
		_, err := s.execute(opSave, accountRequest{Token: token, selectIn: &a})
		return err
	})
}

func (a Accounts) saveWithSelection(userID int64, save func() error) error {
	previous := a.loadActive()
	if err := a.setActive(userID); err != nil {
		return err
	}
	if err := save(); err != nil {
		if restoreErr := a.setActive(previous); restoreErr != nil {
			slog.Warn("could not restore the GitHub account in use", "err", restoreErr)
		}
		return err
	}
	return nil
}

// EnvToken returns the GitHub credential of the environment (GITHUB_TOKEN),
// or nil.
func (a Accounts) EnvToken() *StoredToken { return a.store().envToken() }

// envToken is GITHUB_TOKEN as c's environment sets it, or nil.
func (c *CredentialStore) envToken() *StoredToken {
	token := c.getenv("GITHUB_TOKEN")
	if token == "" {
		return nil
	}
	actor := c.getenv("GITHUB_ACTOR")
	if actor == "" {
		actor = "github-actions"
	}
	return &StoredToken{AccessToken: token, Username: actor}
}

// Load returns GITHUB_TOKEN when it is set, otherwise the account in use.
func (a Accounts) Load() (*StoredToken, error) {
	if token := a.store().envToken(); token != nil {
		return token, nil
	}
	result, err := a.read(opLoad, "")
	return result.Token, err
}

// List lists saved accounts, the most recent sign-in last, and the one in use.
func (a Accounts) List() (logins []string, current string, err error) {
	result, err := a.read(opList, "")
	return result.Logins, result.Current, err
}

// Switch makes a signed-in account the account in use in this data directory.
func (a Accounts) Switch(login string) (*StoredToken, error) {
	request := accountRequest{Login: login}
	c := a.store()
	if c.Bridge {
		result, err := c.operation(opSwitch, request)
		return a.selectAccount(result, err)
	}
	s := c.local()
	var token *StoredToken
	err := s.withLock(func() error {
		result, err := s.execute(opSwitch, request)
		token, err = a.selectAccount(result, err)
		return err
	})
	return token, err
}

func (a Accounts) selectAccount(result accountResult, err error) (*StoredToken, error) {
	if err != nil {
		return nil, err
	}
	if result.Token == nil {
		return nil, notLoggedInError()
	}
	if err := a.setActive(result.Token.UserID); err != nil {
		return nil, err
	}
	return result.Token, nil
}

// Delete signs out of the matching account. Local stores also allow the
// account in use, since their result is not subject to bridge timeouts.
func (a Accounts) Delete(login string) error {
	c := a.store()
	if c.Bridge {
		if strings.TrimSpace(login) == "" {
			return apperr.New(apperr.CodeInvalidArgument, "on WSL, use enbu auth logout --user LOGIN", nil)
		}
		_, err := c.operation(opDelete, accountRequest{Login: login, Active: a.loadActive()})
		return err
	}
	s := c.local()
	return s.withLock(func() error {
		_, err := s.execute(opDelete, accountRequest{Login: login, Active: a.loadActive()})
		return err
	})
}

func (a Accounts) read(operation, login string) (accountResult, error) {
	return a.store().operation(operation, accountRequest{Login: login, Active: a.loadActive()})
}

// loadActive is the user ID this data directory chose, or 0. A missing or
// damaged file only means no choice: the most recent sign-in is used.
func (a Accounts) loadActive() int64 {
	if a.DataDir == "" {
		return 0
	}
	data, err := os.ReadFile(a.activePath())
	if err != nil {
		return 0
	}
	var active activeAccount
	if json.Unmarshal(data, &active) != nil {
		return 0
	}
	return active.UserID
}

func (a Accounts) setActive(userID int64) error {
	if a.DataDir == "" {
		// A relative path would land in the working directory.
		return errors.New("choosing the GitHub account: no data directory")
	}
	path := a.activePath()
	if err := fsutil.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return fmt.Errorf("choosing the GitHub account: %w", err)
	}
	data, err := json.Marshal(activeAccount{UserID: userID})
	if err != nil {
		return err
	}
	if err := fsutil.WriteFileAtomic(path, data, 0o600); err != nil {
		return fmt.Errorf("choosing the GitHub account: %w", err)
	}
	return nil
}

// finishDeviceLogin saves ordinary sign-ins only. A prune must use the
// same GitHub account, and must never replace its everyday credential.
func (c *deviceFlowClient) finishDeviceLogin(ctx context.Context, accessToken string) (*StoredToken, error) {
	login, userID, err := c.user(ctx, accessToken)
	if err != nil {
		return nil, fmt.Errorf("getting GitHub user: %w", err)
	}
	if login == "" || userID <= 0 {
		return nil, errors.New("getting GitHub user: invalid identity response")
	}

	token := &StoredToken{AccessToken: accessToken, Username: login, UserID: userID}
	if c.pruneUserID != 0 {
		if userID != c.pruneUserID {
			return nil, apperr.New(apperr.CodeAuthPruneAccount, "authorize pruning with the active GitHub account", apperr.Params{"account": login})
		}
		return token, nil
	}
	if err := c.accounts.Save(token); err != nil {
		return nil, fmt.Errorf("saving token: %w", err)
	}
	return token, nil
}
