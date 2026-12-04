package app

import (
	"context"
	"encoding/base64"
	"maps"
	"slices"

	"github.com/enbu-net/enbu/pkg/apperr"
	"github.com/enbu-net/enbu/pkg/environment"
)

type EnvironmentFile struct {
	Path string `json:"path"` // slash-separated, relative to the workspace's folder
	Size int    `json:"size"`
}

func fileInfos(files map[string][]byte) []EnvironmentFile {
	out := make([]EnvironmentFile, 0, len(files))
	for _, path := range slices.Sorted(maps.Keys(files)) {
		out = append(out, EnvironmentFile{Path: path, Size: len(files[path])})
	}
	return out
}

func (a *App) ListFiles(ctx context.Context, env string) (files []EnvironmentFile, err error) {
	defer apperr.NormalizeInto(&err)
	s, resolved, err := a.openEnvironment(ctx, env)
	if err != nil {
		return nil, err
	}
	defer s.Close()
	read, err := s.readResource(ctx, s.resource(resolved.Name), true)
	if IsNotFoundError(err) {
		return []EnvironmentFile{}, nil
	}
	if err != nil {
		return nil, err
	}
	if err := conflictError(read.conflicts); err != nil {
		return nil, err
	}
	decoded, err := read.content.Files()
	if err != nil {
		return nil, err
	}
	return fileInfos(decoded), nil
}

// AddFile puts data in target as the file at path, replacing the file there.
// path is relative to the workspace's folder. If that folder already holds
// exactly data at path, this device treats it as written by enbu, so the next
// pull neither asks about it nor refuses to replace it.
func (a *App) AddFile(ctx context.Context, target EnvironmentTarget, path string, data []byte) (err error) {
	defer apperr.NormalizeInto(&err)
	path, err = environment.CleanPath(path)
	if err != nil {
		return err
	}
	if len(data) > environment.MaxFileBytes {
		return environment.FileTooLarge(path)
	}
	s, resolved, reopen, err := a.openTarget(ctx, target)
	if err != nil {
		return err
	}
	workspace, resource := s.workspace, s.resource(resolved.Name)
	encoded := base64.StdEncoding.EncodeToString(data)
	heads, err := a.changeResource(ctx, s, reopen, writeRequest{resource: resource, op: OpAdd, change: func(content environment.Content) error {
		if current, ok := content[environment.FileKey(path)]; ok && current == encoded {
			return errNoChange
		}
		content[environment.FileKey(path)] = encoded
		if err := content.CheckFiles(path); err != nil {
			return err
		}
		// The file is saved here on the next pull, if it is not here
		// already: keep it out of Git before it is shared, and only once
		// it can be, so a refused file leaves .gitignore alone and a
		// .gitignore that cannot be written shares nothing.
		return a.ensureGitignoreFiles([]string{path})
	}})
	if err != nil {
		return err
	}
	a.adoptLocalFile(ctx, workspace, resource, path, data, heads)
	return nil
}
