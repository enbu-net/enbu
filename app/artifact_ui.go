package app

import (
	"context"
	"encoding/hex"
	"errors"

	"github.com/enbu-net/enbu/pkg/apperr"
	"github.com/enbu-net/enbu/pkg/artifact"
)

// ArtifactScreen presents the current files or the exact set of competing
// Controls. Do not display files from a branch the reviewer has not selected.
type ArtifactScreen struct {
	ArtifactPanel
	Branches []ArtifactBranch `json:"branches,omitempty"`
}

func (a *App) ArtifactScreen(ctx context.Context, l ArtifactLocation) (screen ArtifactScreen, err error) {
	defer normalizeError(&err)
	screen.ArtifactPanel, err = a.ArtifactPanel(ctx, l)
	if !errors.Is(err, artifact.ErrControlFork) {
		return screen, err
	}
	branches, management, err := a.artifactBranchStatus(ctx, l)
	if err != nil {
		return ArtifactScreen{}, err
	}
	if len(branches) < 2 {
		// A concurrent administrator resolved the fork between the two reads.
		screen.ArtifactPanel, err = a.ArtifactPanel(ctx, l)
		return screen, err
	}
	screen.ArtifactPanel = ArtifactPanel{Files: []ArtifactRow{}, Recovery: []string{}, Management: management}
	for i := range branches {
		if branches[i].Grants == nil {
			branches[i].Grants = []string{}
		}
		if branches[i].Bindings == nil {
			branches[i].Bindings = []ArtifactBinding{}
		}
	}
	screen.Branches = branches
	return screen, nil
}

func parseArtifactSelection(id string, dst []byte) error {
	if len(id) == len(dst)*2 {
		if _, err := hex.Decode(dst, []byte(id)); err == nil && hex.EncodeToString(dst) == id {
			return nil
		}
	}
	return apperr.New(apperr.CodeInvalidArgument, "invalid artifact selection", nil)
}

// ResolveArtifactBranches requires an explicit choice and the full reviewed
// set. ArtifactResolveControl compares it against a fresh authenticated graph.
func (a *App) ResolveArtifactBranches(ctx context.Context, l ArtifactLocation, selected string, reviewed []string) (err error) {
	defer normalizeError(&err)
	var choice artifact.Digest
	if err := parseArtifactSelection(selected, choice[:]); err != nil {
		return err
	}
	heads := make([]artifact.Digest, len(reviewed))
	for i, head := range reviewed {
		if err := parseArtifactSelection(head, heads[i][:]); err != nil {
			return err
		}
	}
	_, err = a.ArtifactResolveControl(ctx, l, choice, heads)
	if errors.Is(err, artifact.ErrControlFork) {
		return apperr.Wrap(apperr.CodeConflict, "review the current branches", err, nil)
	}
	return err
}

func (a *App) CheckoutArtifactPath(ctx context.Context, l ArtifactLocation, item, path string) (err error) {
	defer normalizeError(&err)
	var id artifact.ID
	if err := parseArtifactSelection(item, id[:]); err != nil {
		return err
	}
	return a.ArtifactCheckout(ctx, l, id, path)
}

// RemoveArtifactPath binds confirmation to the mapping and installed revisions
// shown on this device. A push or a re-add while the dialog is open invalidates it.
func (a *App) RemoveArtifactPath(ctx context.Context, l ArtifactLocation, item, path string, base []string) (err error) {
	defer normalizeError(&err)
	var selected artifactSelection
	if err := parseArtifactSelection(item, selected.id[:]); err != nil {
		return err
	}
	for _, commit := range base {
		version := artifact.Version{Artifact: selected.id}
		if err := parseArtifactSelection(commit, version.Commit[:]); err != nil {
			return err
		}
		selected.observed = append(selected.observed, version)
	}
	_, err = a.removeArtifact(ctx, l, path, &selected)
	return err
}
