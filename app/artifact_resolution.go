package app

import (
	"context"
	"slices"

	"github.com/enbu-net/enbu/pkg/apperr"
	"github.com/enbu-net/enbu/pkg/artifact"
)

// ObservedEdit parses an ordinary edit or a reviewed resolution. An
// ordinary command cannot implicitly resolve several alternatives.
func ObservedEdit(item string, commits []string, resolve bool) (ArtifactInput, error) {
	in := ArtifactInput{resolve: resolve}
	if err := parseArtifactSelection(item, in.ID[:]); err != nil {
		return in, err
	}
	if len(commits) == 0 || len(commits) > 4096 {
		return in, artifact.ErrDependency
	}
	if resolve != (len(commits) > 1) {
		return in, artifact.ErrConflict
	}
	for _, raw := range commits {
		v := artifact.Version{Artifact: in.ID}
		if err := parseArtifactSelection(raw, v.Commit[:]); err != nil {
			return in, err
		}
		in.Observed = append(in.Observed, v)
	}
	slices.SortFunc(in.Observed, artifact.CompareVersions)
	return in, nil
}

// ResolveArtifactCandidate keeps the complete selected assignment, including
// its metadata or a deletion. It never installs bytes into a working copy.
func (a *App) ResolveArtifactCandidate(ctx context.Context, l ArtifactLocation, item, chosen string, reviewed []string) (err error) {
	defer apperr.NormalizeInto(&err)
	in, err := ObservedEdit(item, reviewed, true)
	if err != nil {
		return err
	}
	v := artifact.Version{Artifact: in.ID}
	if err := parseArtifactSelection(chosen, v.Commit[:]); err != nil {
		return err
	}
	if !slices.Contains(in.Observed, v) {
		return artifact.ErrConflict
	}
	in.selected = &v
	_, err = a.ArtifactApply(ctx, l, []ArtifactInput{in})
	return err
}
