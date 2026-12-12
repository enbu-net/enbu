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
	return a.changeControl(ctx, where, s, []artifact.Digest{s.ControlID()}, controlRequest("prune"), func() (artifact.Digest, error) {
		return s.PreparePrune(ctx, s.device.Signer, s.device.Identity)
	})
}

func (a *App) ArtifactPrune(ctx context.Context, where ArtifactLocation, confirmed artifact.Digest) (result int, err error) {
	defer apperr.NormalizeInto(&err)
	s, err := a.artifactSession(ctx, where)
	if err != nil {
		return 0, err
	}
	defer s.close()
	if len(s.pending) != 0 {
		return 0, artifact.ErrDependency
	}
	return s.PruneAt(ctx, s.device.Signer.Public(), s.device.Identity, confirmed)
}
