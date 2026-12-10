package desktop

import "github.com/enbu-net/enbu/app"

// ChangeStorage migrates verified history before updating the shared configuration.
func (s *Service) ChangeStorage(storageURL string) error {
	return s.withRepo(func(a *app.App) error { return a.ChangeStorage(s.context(), storageURL) })
}

// ControlUsage reports how close the member history is to its limits.
func (s *Service) ControlUsage() (app.ControlUsage, error) {
	return withRepoResult(s, func(a *app.App) (app.ControlUsage, error) {
		usage, err := a.ControlUsage(s.context())
		if err != nil {
			return app.ControlUsage{}, err
		}
		return *usage, nil
	})
}

// RefoundWorkspace founds the workspace again in new storage, without its
// history; "" picks the storage. Every member follows by itself.
func (s *Service) RefoundWorkspace(storageURL string) (app.RefoundResult, error) {
	return withRepoResult(s, func(a *app.App) (app.RefoundResult, error) {
		result, err := a.RefoundWorkspace(s.context(), storageURL)
		if err != nil {
			return app.RefoundResult{}, err
		}
		return *result, nil
	})
}

// SuggestStorage is the storage Initialize founds a workspace in when given
// none: GHCR beside the GitHub origin, or under the signed-in account.
func (s *Service) SuggestStorage() (string, error) {
	return withRepoResult(s, func(a *app.App) (string, error) { return a.DefaultStorageURL(s.context()) })
}
