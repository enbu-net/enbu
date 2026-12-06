package app

import (
	"context"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"slices"

	"github.com/enbu-net/enbu/pkg/apperr"
	"github.com/enbu-net/enbu/pkg/config"
	"github.com/enbu-net/enbu/pkg/environment"
	"github.com/enbu-net/enbu/pkg/protocol"
)

// FileCondition is how a file here compares with the environment.
type FileCondition = protocol.FileState

// File conditions FileStatus reports (see protocol.FileState).
const (
	FileSynced    = protocol.FileSynced
	FileChanged   = protocol.FileChanged
	FileOutdated  = protocol.FileOutdated
	FileDiverged  = protocol.FileDiverged
	FileNew       = protocol.FileNew
	FileMissing   = protocol.FileMissing
	FileUntracked = protocol.FileUntracked
	FileRemoved   = protocol.FileRemoved
)

// FileState is how one file here compares with the environment.
type FileState struct {
	Path  string        `json:"path"`
	State FileCondition `json:"state"`
	// Pushable says whether a push that names no file sends this one.
	Pushable bool `json:"pushable"`
}

// FilesStatus is how the files here compare with an environment.
type FilesStatus struct {
	Environment string      `json:"environment"`
	Output      string      `json:"output"` // the environment's .env file
	Files       []FileState `json:"files"`
	// SetAside lists revisions a Control change set aside without vouching
	// for them, oldest first (SetAsideRevision).
	SetAside []SetAsideRevision `json:"set_aside"`
}

func (a *App) FileStatus(ctx context.Context, env string) (status *FilesStatus, err error) {
	defer apperr.NormalizeInto(&err)
	s, resolved, err := a.openEnvironment(ctx, env)
	if err != nil {
		return nil, err
	}
	defer s.Close()
	files := map[string][]byte{}
	read, err := s.readNamed(ctx, resolved.Name)
	if err != nil && !IsNotFoundError(err) {
		return nil, err
	}
	setAside := []SetAsideRevision{}
	if read != nil {
		if err := conflictError(read.conflicts); err != nil {
			return nil, err
		}
		// The list only informs: a failure to work it out (a Control whose
		// policy no longer evaluates) leaves it empty rather than failing
		// the status.
		if found, err := s.setAside(read.view, read.heads); err == nil && found != nil {
			setAside = found
		}
		if files, err = read.content.Files(); err != nil {
			return nil, err
		}
	}
	local, err := a.loadLocalState(s.workspace)
	if err != nil {
		return nil, err
	}
	record := localFiles(local, s.resource(resolved.Name))
	root, err := os.OpenRoot(a.folder())
	if err != nil {
		return nil, err
	}
	defer func() { _ = root.Close() }()
	out := &FilesStatus{Environment: resolved.Name, Output: resolved.Output, Files: []FileState{}, SetAside: setAside}
	paths := slices.Sorted(maps.Keys(files))
	for p := range record {
		if _, ok := files[p]; !ok {
			paths = append(paths, p)
		}
	}
	slices.Sort(paths)
	for _, p := range paths {
		state := fileState(root, p, files, record)
		out.Files = append(out.Files, FileState{Path: p, State: state, Pushable: state.Pushable()})
	}
	return out, nil
}

// fileState looks at path here and asks protocol.ClassifyFile.
func fileState(root *os.Root, path string, files map[string][]byte, record map[string]config.FileRecord) protocol.FileState {
	f := protocol.FileFacts{Recorded: record[path].Digest}
	if there, ok := files[path]; ok {
		f.There = environment.FileDigest(there)
	}
	if _, err := root.Lstat(filepath.FromSlash(path)); !errors.Is(err, os.ErrNotExist) {
		f.Local = protocol.LocalBlocked
		if regularFile(root, path) {
			if here, err := root.ReadFile(filepath.FromSlash(path)); err == nil {
				f.Local, f.Here = protocol.LocalFile, environment.FileDigest(here)
			}
		}
	}
	return protocol.ClassifyFile(f)
}
