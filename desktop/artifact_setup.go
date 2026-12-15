package desktop

import (
	"path/filepath"

	"github.com/enbu-net/enbu/app"
)

func (s *Service) InitArtifact(path, storageURL string) error {
	return s.withRepo(s.onShownRepo(path, func(a *app.App) error {
		_, err := a.InitArtifactRepository(s.context(), filepath.Join(a.RepositoryDir, app.ArtifactDescriptor), storageURL)
		return err
	}))
}

func (s *Service) EnrollArtifact(path, selection string) (app.ArtifactJoinRequest, error) {
	var result app.ArtifactJoinRequest
	err := s.withRepo(s.onArtifact(path, selection, func(a *app.App, l app.ArtifactLocation) error {
		var err error
		result, err = a.ArtifactRequestDocument(s.context(), l)
		return err
	}))
	return result, err
}

func (s *Service) AdmitArtifact(path, selection, request, device string) error {
	return s.withRepo(s.onArtifact(path, selection, func(a *app.App, l app.ArtifactLocation) error {
		_, err := a.AdmitArtifactRequest(s.context(), l, request, device)
		return err
	}))
}

func (s *Service) InspectArtifactEnrollment(path, selection, request string) (app.ArtifactEnrollmentDetails, error) {
	var result app.ArtifactEnrollmentDetails
	err := s.withRepo(s.onArtifact(path, selection, func(a *app.App, l app.ArtifactLocation) error {
		var err error
		result, err = a.InspectArtifactEnrollment(l, request)
		return err
	}))
	return result, err
}
