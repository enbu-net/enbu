package nextrepo

import (
	"context"

	"github.com/enbu-net/enbu/pkg/artifact/nexttrust"
	"github.com/enbu-net/enbu/pkg/signing"
)

// PrepareCandidateFirstCut prepares the narrow independently reverified
// initial direct creation's first cut without any storage or pin write.
func PrepareCandidateFirstCut(ctx context.Context, source *nexttrust.CandidateFixtureReader, in *nexttrust.CandidateFirstCutInput, signer signing.Signer, b nexttrust.CandidateFirstCutBudget) (*nexttrust.CandidateFirstCutPlan, error) {
	return nexttrust.PrepareCandidateFirstCut(ctx, source, in, signer, b)
}
