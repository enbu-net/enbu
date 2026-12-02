package apptest

import "github.com/enbu-net/enbu/pkg/apperr"

// SignedOut is an app.TokenProvider for a GitHub sign-in that has not
// happened, whatever GITHUB_TOKEN or the credential store hold.
type SignedOut struct{}

func (SignedOut) LoadToken() (string, string, error) {
	return "", "", apperr.New(apperr.CodeNotAuthenticated, "not signed in", nil)
}
