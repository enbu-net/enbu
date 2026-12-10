package app

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/enbu-net/enbu/pkg/apperr"
	"github.com/enbu-net/enbu/pkg/config"
	"github.com/enbu-net/enbu/pkg/fsutil"
)

func (a *App) projectPath() string {
	if path, err := config.ProjectConfigPathFrom(a.RepositoryDir); err == nil {
		return path
	}
	return filepath.Join(a.RepositoryDir, "enbu.toml")
}

func (a *App) lockProject(ctx context.Context) (*fsutil.Lock, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	dir, err := filepath.EvalSymlinks(filepath.Dir(a.projectPath()))
	if err != nil {
		return nil, fmt.Errorf("resolving project directory: %w", err)
	}
	info, err := os.Lstat(a.projectPath())
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, fmt.Errorf("checking project configuration: %w", err)
	}
	if err == nil && !info.Mode().IsRegular() {
		return nil, apperr.New(apperr.CodeInvalidArgument, "enbu.toml must be a regular file to change it", nil)
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, err
	}
	defer func() { _ = root.Close() }()
	lockDir, err := openProjectLockDir(root)
	if err != nil {
		return nil, err
	}
	defer func() { _ = lockDir.Close() }()

	info, err = lockDir.Lstat("project.lock")
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	if info != nil && !info.Mode().IsRegular() {
		return nil, apperr.New(apperr.CodeInvalidArgument, "project lock must be a regular file", nil)
	}
	return fsutil.LockFileContext(ctx, a.clock(), lockDir, "project.lock")
}

func openProjectLockDir(root *os.Root) (*os.Root, error) {
	const ignoreName = ".gitignore"
	const ignoreRule = "*\n"
	name := config.ProjectLockDir
	info, err := root.Lstat(name)
	if errors.Is(err, fs.ErrNotExist) {
		// Publish the directory with its ignore rule already in place.
		// A concurrent caller may have installed the same directory.
		temp, createErr := os.MkdirTemp(root.Name(), name+"-")
		if createErr != nil {
			return nil, createErr
		}
		defer func() { _ = os.RemoveAll(temp) }()
		if err := os.WriteFile(filepath.Join(temp, ignoreName), []byte(ignoreRule), 0o644); err != nil { //nolint:gosec // a .gitignore rule, meant to be shared through Git.
			return nil, err
		}
		renameErr := root.Rename(filepath.Base(temp), name)
		info, err = root.Lstat(name)
		if err != nil && renameErr != nil {
			return nil, renameErr
		}
	}
	if err != nil {
		return nil, err
	}
	if !info.IsDir() {
		return nil, apperr.New(apperr.CodeInvalidArgument, "project lock path must be a directory", nil)
	}
	lockDir, err := root.OpenRoot(name)
	if err != nil {
		return nil, err
	}
	if err := checkProjectLockIgnore(lockDir, ignoreName, ignoreRule); err != nil {
		_ = lockDir.Close()
		return nil, err
	}
	return lockDir, nil
}

func checkProjectLockIgnore(dir *os.Root, name, rule string) error {
	invalid := apperr.New(apperr.CodeInvalidArgument, "project lock directory has an unexpected Git exclusion file", nil)
	info, err := dir.Lstat(name)
	if errors.Is(err, fs.ErrNotExist) {
		return invalid
	}
	if err != nil {
		return fmt.Errorf("checking project lock exclusion: %w", err)
	}
	if !info.Mode().IsRegular() || info.Size() != int64(len(rule)) {
		return invalid
	}
	file, err := dir.Open(name)
	if err != nil {
		return fmt.Errorf("opening project lock exclusion: %w", err)
	}
	defer func() { _ = file.Close() }()
	data, err := io.ReadAll(io.LimitReader(file, int64(len(rule)+1)))
	if err != nil {
		return fmt.Errorf("reading project lock exclusion: %w", err)
	}
	if !bytes.Equal(data, []byte(rule)) {
		return invalid
	}
	return nil
}
