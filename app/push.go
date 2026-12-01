package app

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/enbu-net/enbu/pkg/apperr"
	"github.com/enbu-net/enbu/pkg/config"
	"github.com/enbu-net/enbu/pkg/wsp"
	"github.com/opencontainers/go-digest"
	"golang.org/x/text/unicode/norm"
)

// A person changes an environment by changing its files in the folder and
// pushing them. A push merges each file changed here against what this device
// last wrote or took from it (FileRecord.Base) and what the environment holds
// now, line by line (and a .env by variable), so two people changing
// different lines, or different variables, both keep their change. A change
// that does not merge sends nothing until the person picks a side.

// PushOptions choose what a push sends.
type PushOptions struct {
	// Paths are the files to push, relative to the workspace's folder. A path
	// the environment does not hold yet is added. Empty pushes every file of
	// the environment this device has and changed here.
	Paths []string
	// Force sends the local copy even where someone else changed the file
	// in a way that does not merge, replacing their change.
	Force bool
}

// PushResult is what a push did.
type PushResult struct {
	Pushed []string `json:"pushed"` // files whose change went up
	// Merged are pushed files that also took changes someone else made: the
	// copy here was updated to the merged content.
	Merged []string `json:"merged"`
	// Unmerged are merged files whose copy here changed again during the
	// push and so was not updated; a pull brings the merged content.
	Unmerged []string `json:"unmerged"`
	// Updated is set when no file changed here but the push merged several
	// heads or re-encrypted the environment for the current members.
	Updated bool `json:"updated"`
}

// Messages tells the user what the push did.
func (r *PushResult) Messages() []string {
	if len(r.Pushed) == 0 {
		if r.Updated {
			return []string{"No file changed here. Brought the environment up to date for the current members."}
		}
		return []string{"Nothing to push: no file changed here."}
	}
	out := []string{fmt.Sprintf("Pushed %d file(s): %s", len(r.Pushed), strings.Join(r.Pushed, ", "))}
	if len(r.Merged) > 0 {
		out = append(out, fmt.Sprintf("Merged changes from others into: %s", strings.Join(r.Merged, ", ")))
	}
	if len(r.Unmerged) > 0 {
		out = append(out, fmt.Sprintf("Changed here again during the push, so not updated: %s (pull brings the merged content)", strings.Join(r.Unmerged, ", ")))
	}
	return out
}

// pushPlan is one file a push sends.
type pushPlan struct {
	path    string
	local   []byte
	known   bool   // this device wrote or took the file before
	named   bool   // the person named the file
	base    string // the content it wrote or took (base64), if history still holds it
	hasBase bool
}

// PushFiles sends the files changed here to env.
func (a *App) PushFiles(ctx context.Context, env string, opts PushOptions) (result *PushResult, err error) {
	defer apperr.NormalizeInto(&err)
	return a.pushFiles(ctx, env, nil, opts)
}

// PushFilesAt is PushFiles for the environment a frontend showed (see AddSecretAt).
func (a *App) PushFilesAt(ctx context.Context, target EnvironmentTarget, opts PushOptions) (result *PushResult, err error) {
	defer apperr.NormalizeInto(&err)
	if err := checkTarget(target); err != nil {
		return nil, err
	}
	return a.pushFiles(ctx, target.Environment, &target, opts)
}

func (a *App) pushFiles(ctx context.Context, env string, expected *EnvironmentTarget, opts PushOptions) (*PushResult, error) {
	explicit := map[string]bool{}
	for _, p := range opts.Paths {
		clean, err := cleanFilePath(p)
		if err != nil {
			return nil, err
		}
		explicit[clean] = true
	}
	s, resolved, reopen, err := a.openTarget(ctx, env, expected)
	if err != nil {
		return nil, err
	}
	workspace, resource := s.workspace, s.resource(resolved.Name)
	read, err := s.readResource(ctx, resource, nil, true)
	if err != nil && !IsNotFoundError(err) {
		s.Close()
		return nil, err
	}
	var view *wsp.StateView
	if read != nil {
		if err := conflictError(read.conflicts); err != nil {
			s.Close()
			return nil, err
		}
		view = read.view
	}
	plans, err := a.planPush(ctx, s, view, workspace, resource, explicit)
	if err != nil {
		s.Close()
		return nil, err
	}
	result := &PushResult{Pushed: []string{}, Merged: []string{}, Unmerged: []string{}}
	// With no file to send, a push still merges several heads, takes over a
	// head no current writer signed, or replaces a key wrapped for other
	// readers than the policy's, so a member who cannot read the environment
	// yet only needs a reader to push.
	keysCurrent := true
	if read != nil {
		if keysCurrent, err = s.keysCurrent(ctx, resource); err != nil {
			s.Close()
			return nil, err
		}
	}
	single := read != nil && len(read.heads) == 1 && s.headCurrent(read.heads[0])
	if len(plans) == 0 && single && !keysCurrent {
		rotated, err := s.ensureKeys(ctx, resource)
		s.Close()
		if err != nil {
			return nil, err
		}
		result.Updated = rotated
		return result, nil
	}
	if len(plans) == 0 && (read == nil || single) {
		s.Close()
		return result, nil
	}
	final := map[string][]byte{}
	heads, err := a.changeResourceHeads(ctx, s, reopen, resource, opPush, nil, nil, nil, func(secrets map[string]string) error {
		clear(final)
		result.Pushed, result.Merged = []string{}, []string{}
		var conflicts []string
		changed := false
		for _, p := range plans {
			key := fileKey(p.path)
			local := base64.StdEncoding.EncodeToString(p.local)
			current, has := secrets[key]
			next := local
			switch {
			case has && current == local:
				final[p.path] = p.local
				continue
			case opts.Force, !has && (!p.known || p.named), p.hasBase && current == p.base:
				// Forced, added (again, if someone removed it), or
				// unchanged there since this device took it.
			case p.hasBase && has:
				merged, ok := mergeFileContents(key, p.base, local, current)
				if !ok {
					conflicts = append(conflicts, p.path)
					continue
				}
				next = merged
				if merged != local {
					result.Merged = append(result.Merged, p.path)
				}
			default:
				// Removed from the environment, or changed there with no
				// base to merge against.
				conflicts = append(conflicts, p.path)
				continue
			}
			data, err := base64.StdEncoding.DecodeString(next)
			if err != nil {
				return err
			}
			final[p.path] = data
			secrets[key] = next
			result.Pushed = append(result.Pushed, p.path)
			changed = true
			if err := checkFiles(secrets, p.path); err != nil {
				return err
			}
		}
		if len(conflicts) > 0 {
			return apperr.New(apperr.CodeFileConflict, fmt.Sprintf("%s changed here and in the environment differently", strings.Join(conflicts, ", ")),
				apperr.Params{"paths": strings.Join(conflicts, ", ")})
		}
		if !changed {
			return errNoChange
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	result.Updated = read != nil && len(result.Pushed) == 0 && !slices.Equal(heads, read.parents())
	result.Unmerged, err = a.recordPushed(ctx, workspace, resource, plans, final, result.Merged, heads)
	if err != nil {
		return nil, err
	}
	if len(result.Pushed) > 0 {
		if err := a.ensureGitignoreFiles(result.Pushed); err != nil {
			a.emit(fmt.Sprintf("failed to update .gitignore: %v", err))
		}
	}
	return result, nil
}

// planPush reads the files a push sends from the folder: the explicit paths,
// or every file of the record that changed here.
func (a *App) planPush(ctx context.Context, s *session, view *wsp.StateView, workspace, resource string, explicit map[string]bool) ([]pushPlan, error) {
	lock, err := a.lockLocalState(ctx)
	if err != nil {
		return nil, err
	}
	defer func() { _ = lock.Close() }()
	local, err := a.loadLocalState(workspace)
	if err != nil {
		return nil, err
	}
	record := localFiles(local, resource)
	root, err := os.OpenRoot(a.folder())
	if err != nil {
		return nil, err
	}
	defer func() { _ = root.Close() }()
	paths := slices.Sorted(maps.Keys(explicit))
	if len(paths) == 0 {
		paths = slices.Sorted(maps.Keys(record))
	}
	var plans []pushPlan
	for _, path := range paths {
		if !regularFile(root, path) {
			if explicit[path] {
				return nil, apperr.New(apperr.CodeFileMissing, fmt.Sprintf("there is no file %s here", strconv.QuoteToASCII(path)), apperr.Params{"path": path})
			}
			continue // gone here: removing it from the environment is rm's job
		}
		data, err := root.ReadFile(filepath.FromSlash(path))
		if err != nil {
			return nil, err
		}
		if len(data) > MaxFileBytes {
			return nil, fileTooLarge(path)
		}
		rec, known := record[path]
		if known && rec.Digest == fileDigest(data) && !explicit[path] {
			continue
		}
		p := pushPlan{path: path, local: data, known: known, named: explicit[path]}
		if known && view != nil {
			p.base, p.hasBase = s.fileBase(ctx, view, resource, path, rec)
		}
		plans = append(plans, p)
	}
	return plans, nil
}

// fileBase is the content of path that rec says this device last wrote or
// took, from the revisions rec names, while history still holds them. A pull
// of several heads took their merge, which no one revision holds, so the
// heads are merged again.
func (s *session) fileBase(ctx context.Context, view *wsp.StateView, resource, path string, rec config.FileRecord) (string, bool) {
	matches := func(m map[string]string) (string, bool) {
		v, ok := m[fileKey(path)]
		if !ok {
			return "", false
		}
		data, err := base64.StdEncoding.DecodeString(v)
		return v, err == nil && fileDigest(data) == rec.Digest
	}
	var heads []*wsp.VerifiedState
	for _, h := range rec.Base {
		d, err := digest.Parse(h)
		if err != nil || view.States[d] == nil {
			continue
		}
		heads = append(heads, view.States[d])
		m, err := s.decrypt(ctx, view.States[d])
		if err != nil {
			continue
		}
		if v, ok := matches(m); ok {
			return v, true
		}
	}
	if len(heads) < 2 || len(heads) != len(rec.Base) {
		return "", false
	}
	merged, err := s.mergeResourceHeads(ctx, resource, view, heads, nil)
	if err != nil {
		return "", false
	}
	return matches(merged.secrets)
}

// recordPushed records what the environment now holds for the pushed files,
// and writes merged content over the copies here that did not change since
// the push read them. It returns the merged files it could not update.
func (a *App) recordPushed(ctx context.Context, workspace, resource string, plans []pushPlan, final map[string][]byte, merged []string, heads []digest.Digest) ([]string, error) {
	lock, err := a.lockLocalState(ctx)
	if err != nil {
		return nil, err
	}
	defer func() { _ = lock.Close() }()
	local, err := a.loadLocalState(workspace)
	if err != nil {
		return nil, err
	}
	record := localFiles(local, resource)
	root, err := os.OpenRoot(a.folder())
	if err != nil {
		return nil, err
	}
	defer func() { _ = root.Close() }()
	unmerged := []string{}
	for _, p := range plans {
		data, ok := final[p.path]
		if !ok {
			continue
		}
		if slices.Contains(merged, p.path) {
			// The copy here is what the push read: replace it only if it
			// still is.
			if _, err := writeFile(root, p.path, data, fileDigest(p.local), false); err != nil {
				if !errors.Is(err, errFileInTheWay) {
					a.emit(fmt.Sprintf("failed to write %s: %v", p.path, err))
				}
				unmerged = append(unmerged, p.path)
				// What is here is the pushed change on the old base.
				continue
			}
		}
		record[p.path] = config.FileRecord{Digest: fileDigest(data), Base: digestStrings(heads)}
	}
	return unmerged, a.saveLocalState(workspace, local)
}

// RemoveFiles removes the files at paths from env. The copies here stay, and
// enbu forgets it wrote them; other devices' next pull removes theirs, unless
// someone changed them there.
func (a *App) RemoveFiles(ctx context.Context, env string, paths []string) (err error) {
	defer apperr.NormalizeInto(&err)
	return a.removeFiles(ctx, env, nil, paths)
}

// RemoveFilesAt is RemoveFiles for the environment a frontend showed (see AddSecretAt).
func (a *App) RemoveFilesAt(ctx context.Context, target EnvironmentTarget, paths []string) (err error) {
	defer apperr.NormalizeInto(&err)
	if err := checkTarget(target); err != nil {
		return err
	}
	return a.removeFiles(ctx, target.Environment, &target, paths)
}

func (a *App) removeFiles(ctx context.Context, env string, expected *EnvironmentTarget, paths []string) error {
	if len(paths) == 0 {
		return apperr.New(apperr.CodeInvalidArgument, "name the files to remove", nil)
	}
	for i, p := range paths {
		paths[i] = norm.NFC.String(p)
	}
	s, resolved, reopen, err := a.openTarget(ctx, env, expected)
	if err != nil {
		return err
	}
	workspace, resource := s.workspace, s.resource(resolved.Name)
	err = a.changeResource(ctx, s, reopen, resource, opDelete, nil, nil, nil, func(secrets map[string]string) error {
		for _, p := range paths {
			if _, ok := secrets[fileKey(p)]; !ok {
				return apperr.New(apperr.CodeFileMissing, fmt.Sprintf("file %s is not in the environment", strconv.QuoteToASCII(p)), apperr.Params{"path": p})
			}
			delete(secrets, fileKey(p))
		}
		return nil
	})
	if err != nil {
		return err
	}
	lock, err := a.lockLocalState(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = lock.Close() }()
	local, err := a.loadLocalState(workspace)
	if err != nil {
		return err
	}
	record := localFiles(local, resource)
	for _, p := range paths {
		delete(record, p)
	}
	return a.saveLocalState(workspace, local)
}

// File states FileStatus reports.
const (
	FileSynced   = "synced"    // the same here and in the environment
	FileChanged  = "changed"   // changed here: push sends it
	FileOutdated = "outdated"  // changed in the environment: pull brings it
	FileDiverged = "diverged"  // changed here and in the environment: push merges them
	FileNew      = "new"       // in the environment, not here yet: pull asks before writing it
	FileMissing  = "missing"   // written here before and gone since: pull writes it again
	FileBlocked  = "untracked" // a file enbu did not write is in the way: pull --replace overwrites it, push sends it
	FileRemoved  = "removed"   // no longer in the environment: pull removes the copy here if nobody changed it
)

// FileState is how one file here compares with the environment.
type FileState struct {
	Path  string `json:"path"`
	State string `json:"state"`
}

// FilesStatus is how the files here compare with an environment.
type FilesStatus struct {
	Environment string      `json:"environment"`
	Output      string      `json:"output"` // the environment's .env file
	Files       []FileState `json:"files"`
}

// FileStatus compares the files here with env's.
func (a *App) FileStatus(ctx context.Context, env string) (status *FilesStatus, err error) {
	defer apperr.NormalizeInto(&err)
	s, resolved, err := a.openEnvironment(ctx, env)
	if err != nil {
		return nil, err
	}
	defer s.Close()
	files := map[string][]byte{}
	read, err := s.readResource(ctx, s.resource(resolved.Name), nil, true)
	if err != nil && !IsNotFoundError(err) {
		return nil, err
	}
	if read != nil {
		if err := conflictError(read.conflicts); err != nil {
			return nil, err
		}
		if files, err = filesOf(read.secrets); err != nil {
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
	out := &FilesStatus{Environment: resolved.Name, Output: resolved.Output, Files: []FileState{}}
	paths := slices.Sorted(maps.Keys(files))
	for p := range record {
		if _, ok := files[p]; !ok {
			paths = append(paths, p)
		}
	}
	slices.Sort(paths)
	for _, p := range paths {
		out.Files = append(out.Files, FileState{Path: p, State: fileState(root, p, files, record)})
	}
	return out, nil
}

func fileState(root *os.Root, path string, files map[string][]byte, record map[string]config.FileRecord) string {
	there, inEnv := files[path]
	rec, known := record[path]
	if !inEnv {
		return FileRemoved
	}
	if _, err := root.Lstat(filepath.FromSlash(path)); errors.Is(err, os.ErrNotExist) {
		if known {
			return FileMissing
		}
		return FileNew
	}
	if !regularFile(root, path) {
		return FileBlocked
	}
	here, err := root.ReadFile(filepath.FromSlash(path))
	if err != nil {
		return FileBlocked
	}
	switch h, t := fileDigest(here), fileDigest(there); {
	case h == t:
		return FileSynced
	case !known:
		return FileBlocked
	case h == rec.Digest:
		return FileOutdated
	case t == rec.Digest:
		return FileChanged
	default:
		return FileDiverged
	}
}
