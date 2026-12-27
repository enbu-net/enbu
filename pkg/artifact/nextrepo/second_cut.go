package nextrepo

import (
	"context"

	"github.com/enbu-net/enbu/pkg/artifact/nexttrust"
	"github.com/enbu-net/enbu/pkg/signing"
)

func PrepareCandidateSecondUpdate(ctx context.Context, source *nexttrust.CandidateFixtureReader, in *nexttrust.CandidateSecondCutContext, signer signing.Signer, request *nexttrust.CandidateUpdateInput, b nexttrust.CandidateCreationBudget) (*nexttrust.CandidateCreationPlan, error) {
	return nexttrust.PrepareCandidateSecondUpdate(ctx, source, in, signer, request, b)
}
func PrepareCandidateSecondCut(ctx context.Context, source *nexttrust.CandidateFixtureReader, in *nexttrust.CandidateSecondCutInput, signer signing.Signer, b nexttrust.CandidateFirstCutBudget) (*nexttrust.CandidateSecondCutPlan, error) {
	return nexttrust.PrepareCandidateSecondCut(ctx, source, in, signer, b)
}
