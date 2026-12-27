package nexttrust

import (
	"context"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
	"github.com/enbu-net/enbu/pkg/secretmem"
	"github.com/enbu-net/enbu/pkg/signing"
)

// PrepareCandidateMembershipCreation uses a live actual incumbent
// Authority receipt, not an assertion of current role. During pending
// rekey this first candidate allows only a new inline creation; no
// existing version edit or old-DEK reuse is inferred.
func PrepareCandidateMembershipCreation(ctx context.Context, source *CandidateFixtureReader, initial *CandidateFixtureInput, coverage *CandidateFixtureLocator, prior *CandidatePinReceipt, signer signing.Signer, req *CandidateCreationInput, b CandidateCreationBudget) (*CandidateCreationPlan, error) {
	if source == nil || initial == nil || coverage == nil || !prior.valid() || signer == nil || req == nil {
		return nil, artifact.ErrInvalid
	}
	if b.MaxMaterialBytes < 0 || len(req.Data) > b.MaxMaterialBytes || b.MaxChunks < 0 || b.MaxChunks > 4096 || b.MaxPlanBytes <= 0 || len(req.Data) > b.MaxPlanBytes {
		return nil, nextwire.ErrPayloadBudget
	}
	return secretmem.Run(func() (*CandidateCreationPlan, error) {
		reader, err := source.candidateOperation()
		if err != nil {
			return nil, err
		}
		old, err := candidateOpenMembershipPrior(ctx, reader, initial, coverage, prior, b.Fixture)
		if err != nil {
			return nil, err
		}
		defer old.scope.close()
		s := old.scope
		if s.trust.device != s.trust.grant.body.Authority || !signer.Public().Equal(s.trust.card.Key) {
			return nil, artifact.ErrAuthority
		}
		if old.rekey.pending() && req.Blob {
			return nil, ErrHandoverUnsupported
		}
		return candidateAuthorCreation(ctx, s, s.trust.card, signer, req, b)
	})
}
