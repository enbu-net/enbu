package app

import (
	"context"

	"github.com/enbu-net/enbu/pkg/apperr"
	"github.com/enbu-net/enbu/pkg/artifact"
)

func (a *App) ArtifactPreparePrune(ctx context.Context, where ArtifactLocation) (result artifact.Digest, err error) {
	defer apperr.NormalizeInto(&err)
	s, err := a.artifactSession(ctx, where)
	if err != nil {
		return artifact.Digest{}, err
	}
	defer s.close()
	if len(s.pending) != 0 {
		return artifact.Digest{}, artifact.ErrDependency
	}
	id, err := s.PreparePrune(ctx, s.device.Signer, s.device.Identity)
	if err != nil {
		return id, err
	}
	s.pin.Control = id
	return id, s.savePin()
}

func (a *App) ArtifactPrune(ctx context.Context, where ArtifactLocation, confirmed artifact.Digest) (result int, err error) {
	defer apperr.NormalizeInto(&err)
	s, err := a.artifactSession(ctx, where)
	if err != nil {
		return 0, err
	}
	defer s.close()
	if s.ControlID() != confirmed || len(s.pending) != 0 {
		return 0, artifact.ErrDependency
	}
	return s.Prune(ctx, s.device.Signer.Public())
}
