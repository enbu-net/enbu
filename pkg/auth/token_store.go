package auth

import (
	"encoding/json"
	"errors"

	"github.com/enbu-net/enbu/pkg/apperr"
	"github.com/enbu-net/enbu/pkg/winbridge"
)

type StoredToken struct {
	AccessToken string `json:"access_token"`
	Username    string `json:"username"`
	UserID      int64  `json:"user_id"`
}

// storedAccounts contains every GitHub account this OS user
// signed in with, the most recent sign-in last. Which one is in use is not
// kept here but in the data directory (activeAccount), so two data
// directories, such as two people trying a workspace on one computer, can use
// two accounts from one credential store.
type storedAccounts struct {
	Accounts     []StoredToken `json:"accounts"`
	Migration    string        `json:"migration,omitempty"`
	LegacyDigest string        `json:"legacy_digest,omitempty"`
}

func accountOperation(operation string, request accountRequest) (accountResult, error) {
	var result accountResult
	if winbridge.InWSL() {
		err := winbridge.Shared().GitHubAuth(operation, request, &result)
		return result, bridgeAuthError(err)
	}
	return localStores().execute(operation, request)
}

func parseAccounts(data []byte) ([]StoredToken, error) {
	var stored struct {
		Accounts json.RawMessage `json:"accounts"`
	}
	if err := decodeStrict(data, &stored); err != nil {
		return nil, err
	}
	var accounts []StoredToken
	if err := decodeStrict(stored.Accounts, &accounts); err != nil {
		return nil, err
	}
	return accounts, validateAccounts(accounts)
}

func validateAccounts(accounts []StoredToken) error {
	seen := make(map[int64]bool, len(accounts))
	for i := range accounts {
		if err := validateStoredToken(&accounts[i]); err != nil {
			return err
		}
		if seen[accounts[i].UserID] {
			return errors.New("duplicate GitHub account")
		}
		seen[accounts[i].UserID] = true
	}
	return nil
}

func validateStoredToken(token *StoredToken) error {
	if token == nil || token.AccessToken == "" || len(token.AccessToken) > 2048 {
		return errors.New("invalid access token")
	}
	if token.Username == "" || len(token.Username) > 256 || token.UserID <= 0 {
		return errors.New("invalid GitHub identity")
	}
	return nil
}

func notLoggedInError() error {
	return apperr.New(apperr.CodeNotAuthenticated, "not logged in: run 'enbu auth login' to authenticate with GitHub", nil)
}
