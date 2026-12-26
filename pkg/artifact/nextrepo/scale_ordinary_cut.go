package nextrepo

import (
	"context"

	"github.com/enbu-net/enbu/pkg/artifact/nexttrust"
	"github.com/enbu-net/enbu/pkg/signing"
)

func PrepareCandidateScaleOrdinaryCut(ctx context.Context, source *nexttrust.CandidateDeltaFixtureReader, initial *nexttrust.CandidateFixtureInput, prior *nexttrust.CandidateScaleAuthorityReceipt, commits []nexttrust.CandidateFixtureLocator, signer signing.Signer, b nexttrust.CandidateFirstCutBudget) (*nexttrust.CandidateCutPlan, error) {
	return nexttrust.PrepareCandidateScaleOrdinaryCut(ctx, source, initial, prior, commits, signer, b)
}
