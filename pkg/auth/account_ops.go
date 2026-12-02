package auth

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/enbu-net/enbu/pkg/apperr"
)

type accountRequest struct {
	Token  *StoredToken `json:"token,omitempty"`
	Active int64        `json:"active,omitempty"`
	Login  string       `json:"login,omitempty"`

	// selectIn makes a saved account the one in use there.
	selectIn *Accounts
}

type accountResult struct {
	Token   *StoredToken `json:"token,omitempty"`
	Logins  []string     `json:"logins,omitempty"`
	Current string       `json:"current,omitempty"`
}

func (s credentialStores) withLock(fn func() error) error {
	f, err := s.lock()
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	return fn()
}

// ServeGitHubAuth serves only GitHub credential operations on the Windows
// side of the bridge. Active-account IDs come from the caller's WSL data dir.
func ServeGitHubAuth(ctx context.Context, operation string, raw json.RawMessage) (any, error) {
	return SystemCredentials().Serve(ctx, operation, raw)
}

// Serve is ServeGitHubAuth for c, which keeps the accounts on this side.
func (c *CredentialStore) Serve(_ context.Context, operation string, raw json.RawMessage) (any, error) {
	s := c.local()
	switch operation {
	case "diagnose":
		return s.diagnose(), nil
	case "open_device_browser":
		return struct{}{}, openBrowser(deviceVerificationURL)
	case opReset:
		return struct{}{}, s.reset()
	case opSave, opDelete, opLoad, opList, opSwitch:
		var request accountRequest
		if err := decodeStrict(raw, &request); err != nil {
			return nil, err
		}
		if operation == opSave || operation == opDelete {
			var result accountResult
			err := s.withLock(func() error {
				var err error
				result, err = s.execute(operation, request)
				return err
			})
			return result, err
		}
		return s.execute(operation, request)
	default:
		return nil, errors.New("unknown GitHub credential operation")
	}
}

func (s credentialStores) execute(operation string, request accountRequest) (accountResult, error) {
	store, _, err := s.choose()
	if err != nil {
		return accountResult{}, err
	}
	stored, err := store.load()
	if err != nil {
		return accountResult{}, authStoreError(err)
	}
	switch operation {
	case opSave:
		return accountResult{}, saveAccount(store, stored, request)
	case opDelete:
		return accountResult{}, forgetAccount(store, stored, request)
	case opSwitch:
		i := indexOf(stored.Accounts, request.Login)
		if i < 0 {
			return accountResult{}, notSignedInAs(request.Login)
		}
		return accountResult{Token: &stored.Accounts[i]}, nil
	case opList:
		return accountList(stored.Accounts, currentIndex(stored.Accounts, request.Active)), nil
	case opLoad:
		if i := currentIndex(stored.Accounts, request.Active); i >= 0 {
			return accountResult{Token: &stored.Accounts[i]}, nil
		}
		return accountResult{}, notLoggedInError()
	default:
		return accountResult{}, errors.New("unknown GitHub credential operation")
	}
}

// saveAccount stores the request's token in place of any of the same user.
func saveAccount(store credentialStore, stored storedAccounts, request accountRequest) error {
	if err := validateStoredToken(request.Token); err != nil {
		return err
	}
	kept := stored.Accounts[:0]
	for _, account := range stored.Accounts {
		if account.UserID != request.Token.UserID {
			kept = append(kept, account)
		}
	}
	kept = append(kept, *request.Token)
	stored.Accounts = kept
	save := func() error { return authStoreError(store.save(stored)) }
	if request.selectIn != nil {
		return request.selectIn.saveWithSelection(request.Token.UserID, save)
	}
	return save()
}

// forgetAccount removes the named account, or the active one without a name.
func forgetAccount(store credentialStore, stored storedAccounts, request accountRequest) error {
	accounts := stored.Accounts
	i := currentIndex(accounts, request.Active)
	if request.Login != "" {
		if i = indexOf(accounts, request.Login); i < 0 {
			return notSignedInAs(request.Login)
		}
	}
	if i < 0 {
		return nil
	}
	stored.Accounts = slices.Concat(accounts[:i], accounts[i+1:])
	return authStoreError(store.save(stored))
}

func accountList(accounts []StoredToken, current int) accountResult {
	var result accountResult
	for _, account := range accounts {
		result.Logins = append(result.Logins, account.Username)
	}
	if current >= 0 {
		result.Current = accounts[current].Username
	}
	return result
}

func notSignedInAs(login string) error {
	return apperr.New(apperr.CodeInvalidArgument, fmt.Sprintf("not signed in as %q: run 'enbu auth login' to add the account", login), nil)
}

func indexOf(accounts []StoredToken, login string) int {
	for i, a := range accounts {
		if strings.EqualFold(a.Username, login) {
			return i
		}
	}
	return -1
}

func currentIndex(accounts []StoredToken, id int64) int {
	for i, a := range accounts {
		if a.UserID == id {
			return i
		}
	}
	return len(accounts) - 1
}
