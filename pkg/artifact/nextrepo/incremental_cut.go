package nextrepo

import (
	"context"

	"github.com/enbu-net/enbu/pkg/artifact/nexttrust"
	"github.com/enbu-net/enbu/pkg/signing"
)

func PrepareCandidateIncrementalUpdate(ctx context.Context, source *nexttrust.CandidateFixtureReader, initial *nexttrust.CandidateFixtureInput, prior *nexttrust.CandidatePinReceipt, signer signing.Signer, req *nexttrust.CandidateUpdateInput, b *nexttrust.CandidateBoundedAuthorBudget) (*nexttrust.CandidateCreationPlan, error) {
	return nexttrust.PrepareCandidateIncrementalUpdate(ctx, source, initial, prior, signer, req, b)
}
func PrepareCandidateIncrementalCut(ctx context.Context, source *nexttrust.CandidateFixtureReader, initial *nexttrust.CandidateFixtureInput, prior *nexttrust.CandidatePinReceipt, update *nexttrust.CandidateFixtureLocator, signer signing.Signer, b *nexttrust.CandidateBoundedAuthorBudget) (*nexttrust.CandidateCutPlan, error) {
	return nexttrust.PrepareCandidateIncrementalCut(ctx, source, initial, prior, update, signer, b)
}
