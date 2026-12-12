package app

import (
	"context"
	"slices"

	"github.com/enbu-net/enbu/pkg/apperr"
	"github.com/enbu-net/enbu/pkg/artifact"
)

// ArtifactRemove keeps the local file. A tombstone only observes the base
// installed on this device. An unseen remote successor remains a candidate.
func (a *App) ArtifactRemove(ctx context.Context, loc ArtifactLocation, path string) (result ArtifactApplyResult, err error) {
	defer apperr.NormalizeInto(&err)
	return a.removeArtifact(ctx, loc, path, nil)
}

func (a *App) removeArtifact(ctx context.Context, loc ArtifactLocation, path string, expected *artifactSelection) (ArtifactApplyResult, error) {
	var result ArtifactApplyResult
	name, err := a.artifactPath(path)
	if err != nil {
		return result, err
	}
	s, err := a.localArtifactSession(ctx, loc)
	if err != nil {
		return result, err
	}
	defer s.close()
	idx := -1
	for i := range s.files {
		if s.files[i].Path == name {
			idx = i
			break
		}
	}
	if expected != nil && (idx < 0 || s.files[idx].ID != expected.id || !slices.Equal(s.files[idx].input().Observed, expected.observed)) {
		return result, apperr.New(apperr.CodeConflict, "tracked file changed", nil)
	}
	if idx < 0 {
		return result, artifact.ErrInvalid
	}
	tokens, err := s.outboxItems(ctx)
	if err != nil {
		return result, err
	}
	if len(tokens) != 0 {
		return result, artifact.ErrDependency
	}
	f := &s.files[idx]
	if len(f.Base) == 0 {
		s.files = append(s.files[:idx], s.files[idx+1:]...)
		if err := s.sealFiles(); err != nil {
			return result, err
		}
		return result, s.savePin(ctx)
	}
	if err := a.openArtifact(ctx, loc, s, false); err != nil {
		return result, err
	}
	result, err = s.queue(ctx, []ArtifactInput{f.input()})
	if err != nil {
		return result, err
	}
	return s.publishQueued(ctx, result)
}
