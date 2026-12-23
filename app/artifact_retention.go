package app

import (
	"context"

	"github.com/enbu-net/enbu/pkg/artifact"
)

func (a *App) ArtifactPreparePrune(ctx context.Context, where ArtifactLocation) (result artifact.Digest, err error) {
	defer normalizeError(&err)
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
	defer normalizeError(&err)
	storageURL := where.Storage
	if override := a.storageOverride(); override != "" {
		storageURL = override
	}
	if a.Runtime.GHCRDeleteToken == nil || !UsesGitHubLogin(storageURL) {
		return a.pruneArtifact(ctx, where, confirmed)
	}
	pending, err := a.prunePending(ctx, where, confirmed)
	if err != nil || !pending {
		return 0, err
	}
	token, err := a.Runtime.GHCRDeleteToken()
	if err != nil {
		return 0, err
	}
	// Consent can take minutes. Start a new session after it, reloading the
	// device, local pin and current controls before re-verifying this plan.
	authorized := *a
	authorized.Runtime.GHCRDeleteToken = func() (string, error) { return token, nil }
	return authorized.pruneArtifact(ctx, where, confirmed)
}

func (a *App) prunePending(ctx context.Context, where ArtifactLocation, confirmed artifact.Digest) (bool, error) {
	s, err := a.openPruneSession(ctx, where)
	if err != nil {
		return false, err
	}
	defer s.close()
	return s.PrunePending(ctx, s.device.Signer.Public(), s.device.Identity, confirmed)
}

func (a *App) pruneArtifact(ctx context.Context, where ArtifactLocation, confirmed artifact.Digest) (int, error) {
	s, err := a.openPruneSession(ctx, where)
	if err != nil {
		return 0, err
	}
	defer s.close()
	return s.PruneAt(ctx, s.device.Signer.Public(), s.device.Identity, confirmed)
}

func (a *App) openPruneSession(ctx context.Context, where ArtifactLocation) (*artifactSession, error) {
	s, err := a.artifactSession(ctx, where)
	if err != nil {
		return nil, err
	}
	if len(s.pending) != 0 {
		s.close()
		return nil, artifact.ErrDependency
	}
	return s, nil
}
