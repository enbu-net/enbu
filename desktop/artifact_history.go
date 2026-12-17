package desktop

import "github.com/enbu-net/enbu/app"

// GetArtifactHistory exposes the CLI's authorized metadata-only history to
// Wails and the editor sidecar.
func (s *Service) GetArtifactHistory(path, selection, item string) (app.ArtifactHistoryList, error) {
	var result app.ArtifactHistoryList
	err := s.withRepo(s.onArtifact(path, selection, func(a *app.App, l app.ArtifactLocation) error {
		var err error
		result, err = a.ArtifactHistoryForSelection(s.context(), l, item)
		return err
	}))
	return result, err
}
