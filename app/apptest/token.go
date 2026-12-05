package apptest

import (
	"context"
	"errors"
)

// Token is an app.TokenProvider for the GitHub account login with token.
func Token(token, login string) func() (string, string, error) {
	return func() (string, string, error) { return token, login, nil }
}

// TokenErr is an app.TokenProvider that fails with err.
func TokenErr(err error) func() (string, string, error) {
	return func() (string, string, error) { return "", "", err }
}

// Repo is an app.RepoDetector for the GitHub repository owner/repo.
func Repo(owner, repo string) func(context.Context, string) (string, string, error) {
	return func(context.Context, string) (string, string, error) { return owner, repo, nil }
}

// NoRepo is an app.RepoDetector for a folder that is no GitHub repository.
func NoRepo(context.Context, string) (string, string, error) {
	return "", "", errors.New("not a git repository")
}
