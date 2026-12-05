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

	agecrypto "filippo.io/age"
	"github.com/enbu-net/enbu/pkg/apperr"
	"github.com/enbu-net/enbu/pkg/config"
	"github.com/enbu-net/enbu/pkg/environment"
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

type PushOptions struct {
	// Paths are the files to push, relative to the workspace's folder. A path
	// the environment does not hold yet is added. Empty pushes every file of
	// the environment this device has and changed here.
	Paths []string
	// Force sends the local copy even where someone else changed the file
	// in a way that does not merge, replacing their change.
	Force bool
}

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
	// Warnings are what went wrong without failing the push.
	Warnings []Warning `json:"warnings"`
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

// PushFiles sends the files changed here to target.
func (a *App) PushFiles(ctx context.Context, target EnvironmentTarget, opts PushOptions) (result *PushResult, err error) {
	defer apperr.NormalizeInto(&err)
	explicit, err := cleanPaths(opts.Paths)
	if err != nil {
		return nil, err
	}
	s, resolved, reopen, err := a.openTarget(ctx, target)
	if err != nil {
		return nil, err
	}
	workspace, resource := s.workspace, s.resource(resolved.Name)
	read, found, err := s.readPushable(ctx, resource)
	if err != nil {
		s.Close()
		return nil, err
	}
	var view *wsp.StateView
	if found {
		view = read.view
	}
	plans, err := a.planPush(ctx, s, view, workspace, resource, explicit)
	if err != nil {
		s.Close()
		return nil, err
	}
	result = &PushResult{Pushed: []string{}, Merged: []string{}, Unmerged: []string{}, Warnings: []Warning{}}
	if len(plans) == 0 {
		rotated, done, err := s.pushNothing(ctx, read, resource)
		if err != nil || done {
			s.Close()
			result.Updated = rotated
			return result, err
		}
	}
	apply := &pushApply{plans: plans, force: opts.Force, final: map[string][]byte{}, result: result}
	heads, err := a.changeResource(ctx, s, reopen, writeRequest{resource: resource, op: OpPush, change: apply.change})
	if err != nil {
		return nil, err
	}
	result.Updated = read != nil && len(result.Pushed) == 0 && !slices.Equal(heads, read.parents())
	result.Unmerged, result.Warnings, err = a.recordPushed(ctx, workspace, resource, plans, apply.final, result.Merged, heads)
	if err != nil {
		return nil, err
	}
	if len(result.Pushed) > 0 {
		if err := a.ensureGitignoreFiles(result.Pushed); err != nil {
			result.Warnings = append(result.Warnings, gitignoreWarning(err))
		}
	}
	return result, nil
}

// planPush reads the files a push sends from the folder: the explicit paths,
// or every file of the record that changed here.
func (a *App) planPush(ctx context.Context, s *session, view *wsp.StateView, workspace, resource string, explicit map[string]bool) ([]pushPlan, error) {
	var plans []pushPlan
	err := a.updateLocalState(ctx, workspace, func(local *config.LocalConfig) error {
		record := localFiles(local, resource)
		err := a.withFolder(func(root *os.Root) error {
			var err error
			plans, err = readPlans(root, record, explicit)
			return err
		})
		if err != nil {
			return err
		}
		for i := range plans {
			if rec, known := record[plans[i].path]; known && view != nil {
				var err error
				if plans[i].base, plans[i].hasBase, err = s.fileBase(ctx, view, resource, plans[i].path, rec); err != nil {
					return err
				}
			}
		}
		return errNoChange // only read
	})
	return plans, err
}

// readPlans reads the explicit paths from root, or every file of record that
// changed here.
func readPlans(root *os.Root, record map[string]config.FileRecord, explicit map[string]bool) ([]pushPlan, error) {
	paths := slices.Sorted(maps.Keys(explicit))
	if len(paths) == 0 {
		paths = slices.Sorted(maps.Keys(record))
	}
	var plans []pushPlan
	for _, path := range paths {
		if !regularFile(root, path) {
			if explicit[path] {
				return nil, apperr.New(apperr.CodeFileMissing, fmt.Sprintf("there is no file %s here", strconv.QuoteToASCII(path)), apperr.Params{paramPath: path})
			}
			continue // gone here: removing it from the environment is rm's job
		}
		data, err := root.ReadFile(filepath.FromSlash(path))
		if err != nil {
			return nil, err
		}
		if len(data) > environment.MaxFileBytes {
			return nil, environment.FileTooLarge(path)
		}
		rec, known := record[path]
		if known && rec.Digest == environment.FileDigest(data) && !explicit[path] {
			continue
		}
		plans = append(plans, pushPlan{path: path, local: data, known: known, named: explicit[path]})
	}
	return plans, nil
}

// headHolding is the file a head of view holds when it is exactly what this
// device last wrote or took (matches): history no longer holds the revisions
// the record names, as after the workspace was founded again, but the same
// bytes are as good a base.
func (s *session) headHolding(ctx context.Context, view *wsp.StateView, matches func(map[string]string) (string, bool)) (string, bool, error) {
	for _, h := range view.Heads {
		m, err := s.decrypt(ctx, h)
		if unopenable(err) {
			continue
		}
		if err != nil {
			return "", false, err
		}
		if v, ok := matches(m); ok {
			return v, true, nil
		}
	}
	return "", false, nil
}

// fileBase is the content of path that rec says this device last wrote or
// took, from the revisions rec names, while history still holds them. A pull
// of several heads took their merge, which no one revision holds, so the
// heads are merged again.
//
// A base this device cannot open (its key is not wrapped for it, or a
// compaction removed the revision) is no base; any other failure is returned.
func (s *session) fileBase(ctx context.Context, view *wsp.StateView, resource, path string, rec config.FileRecord) (string, bool, error) {
	matches := func(m map[string]string) (string, bool) {
		v, ok := m[environment.FileKey(path)]
		if !ok {
			return "", false
		}
		data, err := base64.StdEncoding.DecodeString(v)
		return v, err == nil && environment.FileDigest(data) == rec.Digest
	}
	var heads []*wsp.VerifiedState
	for _, h := range rec.Base {
		d, err := digest.Parse(h)
		if err != nil || view.States[d] == nil {
			continue
		}
		heads = append(heads, view.States[d])
		m, err := s.decrypt(ctx, view.States[d])
		if unopenable(err) {
			continue
		}
		if err != nil {
			return "", false, err
		}
		if v, ok := matches(m); ok {
			return v, true, nil
		}
	}
	if len(heads) == 0 {
		return s.headHolding(ctx, view, matches)
	}
	if len(heads) < 2 || len(heads) != len(rec.Base) {
		return "", false, nil
	}
	merged, err := s.mergeResourceHeads(ctx, resource, view, heads, nil)
	if unopenable(err) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	v, ok := matches(merged.content)
	return v, ok, nil
}

// unopenable reports whether err says a revision cannot be opened here: no
// key of this device opens it, or its ciphertext is gone.
func unopenable(err error) bool {
	_, gone := errors.AsType[ciphertextGoneError](err)
	_, noKey := errors.AsType[*agecrypto.NoIdentityMatchError](err)
	return gone || noKey
}

// recordPushed records what the environment now holds for the pushed files,
// and writes merged content over the copies here that did not change since
// the push read them. It returns the merged files it could not update, and
// why when it was not because the copy changed.
func (a *App) recordPushed(ctx context.Context, workspace, resource string, plans []pushPlan, final map[string][]byte, merged []string, heads []digest.Digest) ([]string, []Warning, error) {
	unmerged, warnings := []string{}, []Warning{}
	err := a.updateLocalState(ctx, workspace, func(local *config.LocalConfig) error {
		return a.withFolder(func(root *os.Root) error {
			unmerged, warnings = writeBack(root, localFiles(local, resource), plans, final, merged, heads)
			return nil
		})
	})
	return unmerged, warnings, err
}

// writeBack records what the environment holds for the pushed files and
// writes merged content over the copies here that still hold what the push
// read.
func writeBack(root *os.Root, record map[string]config.FileRecord, plans []pushPlan, final map[string][]byte, merged []string, heads []digest.Digest) (unmerged []string, warnings []Warning) {
	unmerged, warnings = []string{}, []Warning{}
	for _, p := range plans {
		data, ok := final[p.path]
		if !ok {
			continue
		}
		if slices.Contains(merged, p.path) {
			// The copy here is what the push read: replace it only if it
			// still is.
			if _, err := writeFile(root, p.path, data, environment.FileDigest(p.local), false); err != nil {
				if !errors.Is(err, errFileInTheWay) {
					warnings = append(warnings, pathWarning(WarningWriteBack, "write", p.path, err))
				}
				unmerged = append(unmerged, p.path)
				// What is here is the pushed change on the old base.
				continue
			}
		}
		record[p.path] = config.FileRecord{Digest: environment.FileDigest(data), Base: digestStrings(heads)}
	}
	return unmerged, warnings
}

// RemoveFiles removes the files at paths from target. The copies here stay,
// and enbu forgets it wrote them; other devices' next pull removes theirs,
// unless someone changed them there.
func (a *App) RemoveFiles(ctx context.Context, target EnvironmentTarget, paths []string) (err error) {
	defer apperr.NormalizeInto(&err)
	if len(paths) == 0 {
		return apperr.New(apperr.CodeInvalidArgument, "name the files to remove", nil)
	}
	// Paths are compared as stored, without cleanFilePath: a member can
	// write any key directly, and a file at a path enbu refuses to write
	// must still be removable.
	paths = slices.Clone(paths)
	for i, p := range paths {
		paths[i] = norm.NFC.String(p)
	}
	s, resolved, reopen, err := a.openTarget(ctx, target)
	if err != nil {
		return err
	}
	workspace, resource := s.workspace, s.resource(resolved.Name)
	_, err = a.changeResource(ctx, s, reopen, writeRequest{resource: resource, op: OpDelete, change: func(content environment.Content) error {
		for _, p := range paths {
			if _, ok := content[environment.FileKey(p)]; !ok {
				return apperr.New(apperr.CodeFileMissing, fmt.Sprintf("file %s is not in the environment", strconv.QuoteToASCII(p)), apperr.Params{paramPath: p})
			}
			delete(content, environment.FileKey(p))
		}
		return nil
	}})
	if err != nil {
		return err
	}
	return a.updateLocalState(ctx, workspace, func(local *config.LocalConfig) error {
		record := localFiles(local, resource)
		for _, p := range paths {
			delete(record, p)
		}
		return nil
	})
}
