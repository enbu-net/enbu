package app

import (
	"context"
	"os"
	"slices"

	"github.com/enbu-net/enbu/pkg/apperr"
	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/repository"
)

// ArtifactPullPlan keeps the exact versions shown while a terminal asks
// about new paths. The caller approves paths, never computes version IDs.
type ArtifactPullPlan struct {
	repo     string
	selected map[string]*artifactPullReview
	tracked  []string
	Pending  []string `json:"pending"`
}

type artifactSelection struct {
	id       artifact.ID
	observed []artifact.Version
}

// A base is the local mapping, including which revisions a future edit
// would observe. Two revisions may contain identical bytes.
type artifactLocalBase struct {
	tracked bool
	digest  string
	commits []artifact.Digest
}

func (f *ArtifactFile) localBase() artifactLocalBase {
	if f == nil {
		return artifactLocalBase{}
	}
	return artifactLocalBase{tracked: true, digest: f.Digest, commits: f.Base}
}

type artifactPullReview struct {
	artifactSelection
	base  artifactLocalBase
	local *string // empty digest means absent; nil means not reviewable
}

func (r *artifactPullReview) matches(p *artifactOutput) bool {
	return r != nil && r.local != nil && r.id == p.id && slices.Equal(r.observed, p.view.Observed) &&
		r.base.tracked == p.previous.tracked && r.base.digest == p.previous.digest &&
		slices.Equal(r.base.commits, p.previous.commits)
}

func (a *App) PreviewArtifactPull(ctx context.Context, l ArtifactLocation) (result ArtifactPullPlan, err error) {
	defer apperr.NormalizeInto(&err)
	s, err := a.openArtifactSession(ctx, l, true)
	if err != nil {
		return result, err
	}
	defer s.close()
	result.repo = l.Selection()
	result.selected = map[string]*artifactPullReview{}
	tracked := map[artifact.ID]*ArtifactFile{}
	for i := range s.files {
		tracked[s.files[i].ID] = &s.files[i]
	}
	for _, row := range s.Query() {
		file := tracked[row.ID]
		name, sel, err := selectArtifactOutput(&row, file)
		if err != nil {
			return result, err
		}
		if len(sel.observed) == 0 {
			continue
		}
		path, err := a.artifactPath(name)
		if err != nil || path != name {
			return result, artifact.ErrInvalid
		}
		if _, exists := result.selected[path]; exists {
			return result, artifact.ErrConflict
		}
		result.selected[path] = &artifactPullReview{artifactSelection: sel, base: file.localBase()}
		if file != nil {
			result.tracked = append(result.tracked, path)
		} else {
			result.Pending = append(result.Pending, path)
		}
	}
	slices.Sort(result.tracked)
	slices.Sort(result.Pending)
	return result, a.capturePullDigests(ctx, result.selected)
}

func (a *App) capturePullDigests(ctx context.Context, selected map[string]*artifactPullReview) error {
	if len(selected) == 0 {
		return nil
	}
	return a.withFolder(func(root *os.Root) error {
		for path, review := range selected {
			if err := ctx.Err(); err != nil {
				return err
			}
			// An inaccessible new path must not block a tracked-only pull.
			if digest, err := artifactOutputDigest(root, path); err == nil {
				review.local = &digest
			}
		}
		return nil
	})
}

func (a *App) ApplyArtifactPull(ctx context.Context, l ArtifactLocation, p ArtifactPullPlan, allowNew bool) (written []string, err error) {
	defer apperr.NormalizeInto(&err)
	if l.Selection() != p.repo {
		return nil, artifact.ErrConflict
	}
	paths := slices.Clone(p.tracked)
	if allowNew {
		paths = append(paths, p.Pending...)
	}
	if len(paths) == 0 {
		return []string{}, nil
	}
	return a.pullArtifactPaths(ctx, l, paths, p.selected)
}

func selectArtifactOutput(row *repository.ArtifactState, file *ArtifactFile) (string, artifactSelection, error) {
	sel := artifactSelection{id: row.ID}
	var name string
	if file != nil {
		name = file.Path
	}
	for i := range row.Candidates {
		c := &row.Candidates[i]
		if c.Value == nil {
			continue
		}
		if name == "" {
			name = c.Value.Metadata.Name
		}
		if file == nil && name != c.Value.Metadata.Name {
			return "", sel, artifact.ErrConflict
		}
		sel.observed = append(sel.observed, c.Version)
	}

	if len(sel.observed) != 0 && len(sel.observed) != len(row.Candidates) {
		return "", sel, artifact.ErrConflict
	}
	return name, sel, nil
}
