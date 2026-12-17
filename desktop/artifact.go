package desktop

import "github.com/enbu-net/enbu/app"

func (s *Service) onArtifact(path, selection string, fn func(*app.App, app.ArtifactLocation) error) func(*app.App) error {
	return s.onShownRepo(path, func(a *app.App) error {
		loc, err := a.ArtifactLocation()
		if err != nil || loc.Selection() != selection {
			return errRepositoryChanged()
		}
		return fn(a, loc)
	})
}

func (s *Service) GetArtifacts(path, selection string) (app.ArtifactScreen, error) {
	var result app.ArtifactScreen
	err := s.withRepo(s.onArtifact(path, selection, func(a *app.App, l app.ArtifactLocation) error {
		var err error
		result, err = a.ArtifactScreen(s.context(), l)
		return err
	}))
	return result, err
}

func (s *Service) TrackArtifact(path, selection, file string) error {
	return s.withRepo(s.onArtifact(path, selection, func(a *app.App, l app.ArtifactLocation) error { return a.TrackArtifactPath(s.context(), l, file) }))
}

func (s *Service) PushArtifacts(path, selection string) error {
	return s.withRepo(s.onArtifact(path, selection, func(a *app.App, l app.ArtifactLocation) error {
		_, err := a.ArtifactPush(s.context(), l)
		return err
	}))
}

func (s *Service) PullArtifact(path, selection, item, file string) error {
	return s.withRepo(s.onArtifact(path, selection, func(a *app.App, l app.ArtifactLocation) error {
		return a.CheckoutArtifactPath(s.context(), l, item, file)
	}))
}

func (s *Service) RecoverArtifact(path, selection, commit string) error {
	return s.withRepo(s.onArtifact(path, selection, func(a *app.App, l app.ArtifactLocation) error { return a.RecoverArtifactCommit(s.context(), l, commit) }))
}

func (s *Service) RetryArtifactControl(path, selection, control string) error {
	return s.withRepo(s.onArtifact(path, selection, func(a *app.App, l app.ArtifactLocation) error {
		return a.RetryArtifactControl(s.context(), l, control)
	}))
}

func (s *Service) ResolveArtifactControl(path, selection, chosen string, reviewed []string) error {
	return s.withRepo(s.onArtifact(path, selection, func(a *app.App, l app.ArtifactLocation) error {
		return a.ResolveArtifactBranches(s.context(), l, chosen, reviewed)
	}))
}

func (s *Service) RemoveArtifact(path, selection, item, file string, base []string) error {
	return s.withRepo(s.onArtifact(path, selection, func(a *app.App, l app.ArtifactLocation) error {
		return a.RemoveArtifactPath(s.context(), l, item, file, base)
	}))
}

func (s *Service) ResolveArtifactCandidate(path, selection, item, chosen string, reviewed []string) error {
	return s.withRepo(s.onArtifact(path, selection, func(a *app.App, l app.ArtifactLocation) error {
		return a.ResolveArtifactCandidate(s.context(), l, item, chosen, reviewed)
	}))
}

func (s *Service) PreviewArtifactRecovery(path, selection, commit string) (app.ArtifactRecoveryPreview, error) {
	var result app.ArtifactRecoveryPreview
	err := s.withRepo(s.onArtifact(path, selection, func(a *app.App, l app.ArtifactLocation) error {
		var err error
		result, err = a.PreviewArtifactRecoveryCommit(s.context(), l, commit)
		return err
	}))
	return result, err
}
