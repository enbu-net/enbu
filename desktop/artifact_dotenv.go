package desktop

import "github.com/enbu-net/enbu/app"

func (s *Service) TrackDotenvArtifact(path, selection, file string) error {
	return s.withRepo(s.onArtifact(path, selection, func(a *app.App, l app.ArtifactLocation) error {
		return a.TrackDotenvArtifactPath(s.context(), l, file)
	}))
}

func (s *Service) ReadArtifactDotenv(path, selection, item, file string) (app.DotenvSnapshot, error) {
	var result app.DotenvSnapshot
	err := s.withRepo(s.onArtifact(path, selection, func(a *app.App, l app.ArtifactLocation) error {
		var err error
		result, err = a.ReadArtifactDotenv(s.context(), l, item, file)
		return err
	}))
	return result, err
}

func (s *Service) SaveArtifactDotenv(path, selection, item, file, revision string, entries []app.DotenvEntry) (app.DotenvSaveResult, error) {
	var proposal app.DotenvSaveResult
	err := s.withRepo(s.onArtifact(path, selection, func(a *app.App, l app.ArtifactLocation) error {
		var err error
		proposal, err = a.SaveArtifactDotenv(s.context(), l, item, file, revision, entries)
		return err
	}))
	return proposal, err
}

// SetDotenvEditorOpen gates normal native window close while the editor is
// open. The webview acquires the gate before exposing editable inputs.
func (s *Service) SetDotenvEditorOpen(open bool) {
	s.dotenvOpen.Store(open)
}

// DotenvEditorOpen is the host-side reading of the close gate. It crosses
// no bridge and does not record any contents.
func DotenvEditorOpen(s *Service) bool {
	return s.dotenvOpen.Load()
}
