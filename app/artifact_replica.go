package app

import (
	"context"
	"errors"
	"slices"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/repository"
	"github.com/enbu-net/enbu/pkg/storage"
)

// advance stages recovery before replacing the local view. A missing dependency
// of a previously accepted change blocks the cut. A newly discovered old
// change can instead wait for a history grant or a dependency to arrive.
func (p *artifactPin) advance(view *repository.Workspace, preserve func(artifact.Digest) error) ([]artifact.Digest, error) {
	next := view.Proofs()
	absent, err := artifact.CheckCoverage(p.Accepted, next)
	if err != nil {
		return nil, err
	}
	if len(absent) > 0 && p.Control == view.ControlID() {
		return nil, artifact.ErrDependency
	}
	saved := make(map[artifact.Digest]bool, len(p.Recovery))
	for _, id := range p.Recovery {
		saved[id] = true
	}
	for _, id := range absent {
		if saved[id] {
			continue
		}
		if err := preserve(id); err != nil {
			return nil, err
		}
		saved[id] = true
	}
	var waiting []artifact.Digest
	for _, id := range view.OutsideCut() {
		if saved[id] || view.Imported(id) {
			continue
		}
		if err := preserve(id); err != nil {
			switch {
			case errors.Is(err, artifact.ErrInvalid):
				// A Commit that cannot be read is never recovered. Anyone
				// holding an earlier epoch key can publish one, so it must
				// not stop this device from loading the workspace.
				continue
			case errors.Is(err, artifact.ErrAuthority), errors.Is(err, storage.ErrNotFound):
				waiting = append(waiting, id)
				continue
			}
			return nil, err
		}
		saved[id] = true
	}
	p.Recovery = nil
	for id := range saved {
		if !view.Imported(id) && !view.AcceptedCommit(id) {
			p.Recovery = append(p.Recovery, id)
		}
	}
	slices.SortFunc(p.Recovery, func(a, b artifact.Digest) int { return slices.Compare(a[:], b[:]) })
	p.Control, p.Accepted = view.ControlID(), next
	return waiting, nil
}

// Publishing may have raced a cut. Include the sent ID in discovery even
// when the backend has not yet updated its listing.
func (s *artifactSession) refresh(ctx context.Context, id artifact.Digest) error {
	// A publish can race a Control change made after the initial listing.
	s.repo.Store = storage.Operation(s.repo.Store)
	controls, err := s.repo.OpenControls(ctx, s.pin.Control)
	if err != nil {
		return err
	}
	view, pending, waiting, err := openArtifactFor(ctx, s.repo, controls, s.device, s.scope, &s.pin, s.directory, repository.LoadOptions{Include: []artifact.Digest{id}})
	if err != nil {
		return err
	}
	pending = append(pending, waiting...)
	s.Workspace, s.pending = view, pending
	return nil
}
