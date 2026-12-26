package app

import (
	"context"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/enbu-net/enbu/pkg/apperr"
	"github.com/enbu-net/enbu/pkg/artifact"
)

// ArtifactPull installs only explicitly selected outputs. Every selected
// path is resolved before any writes, including collisions with local mappings.
func (a *App) ArtifactPull(ctx context.Context, where ArtifactLocation, paths []string) (written []string, err error) {
	defer normalizeError(&err)
	if len(paths) == 0 {
		return nil, artifact.ErrInvalid
	}
	return a.pullArtifactPaths(ctx, where, paths, nil)
}

func (a *App) pullArtifactPaths(ctx context.Context, where ArtifactLocation, paths []string, review map[string]*artifactPullReview) (written []string, err error) {
	s, err := a.artifactSession(ctx, where)
	if err != nil {
		return nil, err
	}
	defer s.close()
	plans := make([]artifactOutput, 0, len(paths))
	for _, name := range paths {
		path, err := a.artifactPath(name)
		if err != nil {
			return nil, err
		}
		plan, err := s.planOutput(ctx, path)
		if err != nil {
			return nil, err
		}
		if review != nil {
			selected := review[path]
			if !selected.matches(&plan) {
				return nil, artifact.ErrConflict
			}
			plan.local = selected.local
		}
		if slices.ContainsFunc(plans, func(p artifactOutput) bool { return strings.EqualFold(p.path, path) || p.id == plan.id }) {
			return nil, artifact.ErrConflict
		}
		plans = append(plans, plan)
	}
	err = a.withFolder(func(root *os.Root) error {
		if err := checkReviewedOutputs(root, plans); err != nil {
			return err
		}
		for i := range plans {
			if err := s.installOutput(ctx, root, &plans[i]); err != nil {
				return err
			}
			written = append(written, plans[i].path)
		}
		return nil
	})
	return written, err
}

type artifactOutput struct {
	id       artifact.ID
	path     string
	previous artifactLocalBase
	local    *string
	view     *artifact.MergeView
}

func (s *artifactSession) planOutput(ctx context.Context, path string) (artifactOutput, error) {
	choices := map[artifact.ID]bool{}
	mapped := map[artifact.ID]bool{}
	plan := artifactOutput{path: path}
	for i := range s.files {
		f := &s.files[i]
		mapped[f.ID] = true
		if strings.EqualFold(path, f.Path) {
			if path != f.Path {
				return plan, artifact.ErrConflict
			}
			choices[f.ID] = true
			plan.previous = f.localBase()
		}
	}
	for _, state := range s.Query() {
		if mapped[state.ID] {
			continue
		}
		for _, candidate := range state.Candidates {
			if candidate.Value != nil && strings.EqualFold(candidate.Value.Metadata.Name, path) {
				choices[state.ID] = true
			}
		}
	}
	if len(choices) != 1 {
		return plan, artifact.ErrConflict
	}
	for id := range choices {
		plan.id = id
	}
	view, err := s.ReadView(ctx, plan.id)
	if err != nil {
		return plan, err
	}
	if !mapped[plan.id] && view.Metadata.Name != path {
		return plan, artifact.ErrConflict
	}
	plan.view = view
	return plan, nil
}

// Recheck every approved output before writing even the first one.
func checkReviewedOutputs(root *os.Root, plans []artifactOutput) error {
	for i := range plans {
		if plans[i].local != nil {
			if err := plans[i].checkLocal(root); err != nil {
				return err
			}
		}
	}
	return nil
}

// Missing and empty are distinct: a present file always has a SHA-384 digest.
func artifactOutputDigest(root *os.Root, path string) (string, error) {
	if _, err := root.Lstat(filepath.FromSlash(path)); errors.Is(err, os.ErrNotExist) {
		return "", nil
	} else if err != nil {
		return "", err
	}
	return artifactFileDigest(root, path)
}

func (p *artifactOutput) digest() string {
	wanted := p.view.Material.Identity().Digest
	return hex.EncodeToString(wanted[:])
}

func (p *artifactOutput) checkLocal(root *os.Root) error {
	actual, err := artifactOutputDigest(root, p.path)
	if err != nil {
		return err
	}
	if p.local != nil && *p.local != actual {
		return artifact.ErrConflict
	}
	if actual != "" && actual != p.previous.digest && actual != p.digest() {
		// The file differs from what enbu last wrote: the person edited it
		// and has not sent the edit, so writing over it would lose it.
		return apperr.Wrap(apperr.CodeLocalChanges, "", errFileInTheWay, apperr.Params{"path": p.path})
	}
	return nil
}

func (s *artifactSession) installOutput(ctx context.Context, root *os.Root, plan *artifactOutput) error {
	if err := checkWritablePath(root, plan.path); err != nil {
		return err
	}
	native := filepath.FromSlash(plan.path)
	if err := root.MkdirAll(filepath.Dir(native), 0o755); err != nil {
		return err
	}
	if err := checkWritablePath(root, plan.path); err != nil {
		return err
	}
	if plan.local == nil {
		if err := plan.checkLocal(root); err != nil {
			return err
		}
	}
	file := ArtifactFile{ID: plan.id, Path: plan.path, Metadata: plan.view.Metadata, Digest: plan.digest()}
	for _, version := range plan.view.Observed {
		file.Base = append(file.Base, version.Commit)
	}
	if err := s.keepBase(ctx, &file); err != nil {
		return err
	}
	s.files = slices.DeleteFunc(s.files, func(f ArtifactFile) bool { return f.ID == file.ID })
	s.files = append(s.files, file)
	if err := s.sealFiles(); err != nil {
		return err
	}
	return s.installVerified(ctx, root, plan)
}

func (s *artifactSession) installVerified(ctx context.Context, root *os.Root, plan *artifactOutput) error {
	// Protect both the staging file and the final name before decrypting.
	if err := ignoreOutput(ctx, root, plan.path); err != nil {
		return err
	}
	var lock *pinLock
	defer func() {
		if lock != nil {
			_ = lock.Close()
		}
	}()
	err := writeStaged(root, plan.path, func(f *os.File) error {
		return s.WriteView(ctx, plan.view, f)
	}, func() error {
		var err error
		lock, err = s.lockState(ctx)
		if err != nil {
			return err
		}
		return plan.checkLocal(root)
	})
	if err != nil {
		return err
	}
	if err := lock.writePin(); err != nil {
		// The verified file is already in place, even though its base was not saved.
		return apperr.Wrap(apperr.CodeArtifactTrackingUnsaved, "", err, nil)
	}
	return nil
}

// ArtifactCheckout assigns a distinct output to one selected ID. Never move
// another mapping or orphan the existing base of a dirty working copy.
func (a *App) ArtifactCheckout(ctx context.Context, l ArtifactLocation, id artifact.ID, name string) (err error) {
	defer normalizeError(&err)
	path, err := a.artifactPath(name)
	if err != nil {
		return err
	}
	s, err := a.artifactSession(ctx, l)
	if err != nil {
		return err
	}
	defer s.close()
	plan := artifactOutput{id: id, path: path}
	for i := range s.files {
		f := &s.files[i]
		if f.ID == id {
			if f.Path != path {
				return artifact.ErrConflict
			}
			plan.previous = f.localBase()
		} else if strings.EqualFold(f.Path, path) {
			return artifact.ErrConflict
		}
	}
	plan.view, err = s.ReadView(ctx, id)
	if err != nil {
		return err
	}
	return a.withFolder(func(root *os.Root) error { return s.installOutput(ctx, root, &plan) })
}

type ArtifactSyncResult struct {
	Sent    ArtifactApplyResult `json:"sent"`
	Written []string            `json:"written"`
}

// ArtifactSync preserves the outcome of a successful push when a later
// selected output cannot be installed. Each phase checks current authority.
func (a *App) ArtifactSync(ctx context.Context, l ArtifactLocation, paths []string) (result ArtifactSyncResult, err error) {
	defer normalizeError(&err)
	if len(paths) == 0 {
		return result, artifact.ErrInvalid
	}
	for _, p := range paths {
		if _, err := a.artifactPath(p); err != nil {
			return result, err
		}
	}
	result.Sent, err = a.ArtifactPush(ctx, l)
	if err != nil {
		return result, err
	}
	result.Written, err = a.ArtifactPull(ctx, l, paths)
	return result, err
}
