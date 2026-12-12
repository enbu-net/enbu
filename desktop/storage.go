package desktop

import "github.com/enbu-net/enbu/app"

// SuggestStorage proposes a GHCR package beside the GitHub origin or under the signed-in account.
func (s *Service) SuggestStorage() (string, error) {
	return withRepoResult(s, func(a *app.App) (string, error) { return a.DefaultStorageURL(s.context()) })
}
