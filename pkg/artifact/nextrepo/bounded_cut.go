package nextrepo

import (
	"context"

	"github.com/enbu-net/enbu/pkg/artifact/nexttrust"
	"github.com/enbu-net/enbu/pkg/signing"
)

func PrepareCandidateBoundedUpdate(ctx context.Context, source *nexttrust.CandidateFixtureReader, past *nexttrust.CandidateFixtureSequenceInput, signer signing.Signer, req *nexttrust.CandidateUpdateInput, b *nexttrust.CandidateBoundedAuthorBudget) (*nexttrust.CandidateCreationPlan, error) {
	return nexttrust.PrepareCandidateBoundedUpdate(ctx, source, past, signer, req, b)
}
func PrepareCandidateBoundedCut(ctx context.Context, source *nexttrust.CandidateFixtureReader, past *nexttrust.CandidateFixtureSequenceInput, update *nexttrust.CandidateFixtureLocator, signer signing.Signer, b *nexttrust.CandidateBoundedAuthorBudget) (*nexttrust.CandidateCutPlan, error) {
	return nexttrust.PrepareCandidateBoundedCut(ctx, source, past, update, signer, b)
}
