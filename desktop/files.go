package desktop

import (
	"encoding/base64"

	"github.com/enbu-net/enbu/app"
	"github.com/enbu-net/enbu/pkg/apperr"
)

// FileStatus compares the files in the folder with env's (see app.FileStatus).
func (s *Service) FileStatus(env string) (app.FilesStatus, error) {
	return withRepoResult(s, func(a *app.App) (app.FilesStatus, error) {
		status, err := a.FileStatus(s.context(), env)
		if err != nil {
			return app.FilesStatus{}, err
		}
		return *status, nil
	})
}

// AddFile puts content (standard base64) in the environment the frontend
// showed as the file at path, relative to the workspace folder. The person
// picks a file and where the team's pulls save it; when the folder already
// holds that content there, it counts as written by enbu here.
func (s *Service) AddFile(repoPath string, target app.EnvironmentTarget, path, content string) error {
	return s.withRepo(s.onShownRepo(repoPath, func(a *app.App) error {
		if err := requireShown(target); err != nil {
			return err
		}
		data, err := base64.StdEncoding.DecodeString(content)
		if err != nil {
			return apperr.Wrap(apperr.CodeInvalidArgument, "the file content is not base64", err, nil)
		}
		return a.AddFile(s.context(), target, path, data)
	}))
}

// PushFiles sends the files changed in the folder to the environment the
// frontend showed (see app.PushFiles): paths, or every changed file when
// empty. force keeps the local version over a change that does not merge.
func (s *Service) PushFiles(repoPath string, target app.EnvironmentTarget, paths []string, force bool) (app.PushResult, error) {
	return withRepoResult(s, func(a *app.App) (app.PushResult, error) {
		if !s.matchesSelectedRepository(repoPath) || a.RepositoryDir != repoPath {
			return app.PushResult{}, errRepositoryChanged()
		}
		if err := requireShown(target); err != nil {
			return app.PushResult{}, err
		}
		result, err := a.PushFiles(s.context(), target, app.PushOptions{Paths: paths, Force: force})
		if err != nil {
			return app.PushResult{}, err
		}
		return *result, nil
	})
}

// RemoveFiles removes the files at paths from the environment the frontend
// showed; the copies in the folder stay.
func (s *Service) RemoveFiles(repoPath string, target app.EnvironmentTarget, paths []string) error {
	return s.withRepo(s.onShownRepo(repoPath, func(a *app.App) error {
		if err := requireShown(target); err != nil {
			return err
		}
		return a.RemoveFiles(s.context(), target, paths)
	}))
}
