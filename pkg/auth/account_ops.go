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
func ServeGitHubAuth(_ context.Context, operation string, raw json.RawMessage) (any, error) {
	s := localStores()
	switch operation {
	case "diagnose":
		return s.diagnose(), nil
	case "open_device_browser":
		return struct{}{}, openBrowser(deviceVerificationURL)
	case opMigrate, opReset:
		return struct{}{}, s.maintain(operation)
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
	var result accountResult
	store, _, err := s.choose(false)
	if err != nil {
		return result, err
	}
	stored, err := store.load()
	if err != nil {
		return result, authStoreError(err)
	}
	accounts := stored.Accounts
	i := currentIndex(accounts, request.Active)
	switch operation {
	case opSave:
		if err := validateStoredToken(request.Token); err != nil {
			return result, err
		}
		kept := accounts[:0]
		for _, account := range accounts {
			if account.UserID != request.Token.UserID {
				kept = append(kept, account)
			}
		}
		kept = append(kept, *request.Token)
		stored.Accounts = kept
		save := func() error { return authStoreError(store.save(stored)) }
		if request.selectIn != nil {
			return result, request.selectIn.saveWithSelection(request.Token.UserID, save)
		}
		return result, save()
	case opDelete, opSwitch:
		if operation == opSwitch || request.Login != "" {
			if i = indexOf(accounts, request.Login); i < 0 {
				return result, apperr.New(apperr.CodeInvalidArgument, fmt.Sprintf("not signed in as %q: run 'enbu auth login' to add the account", request.Login), nil)
			}
		}
		if operation == opDelete {
			if i < 0 {
				return result, nil
			}
			stored.Accounts = slices.Concat(accounts[:i], accounts[i+1:])
			return result, authStoreError(store.save(stored))
		}
	case opList:
		for _, account := range accounts {
			result.Logins = append(result.Logins, account.Username)
		}
		if i >= 0 {
			result.Current = accounts[i].Username
		}
		return result, nil
	case opLoad:
	default:
		return result, errors.New("unknown GitHub credential operation")
	}
	if i < 0 {
		return result, notLoggedInError()
	}
	result.Token = &accounts[i]
	return result, nil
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
