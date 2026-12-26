package nextrepo

import (
	"context"

	"github.com/enbu-net/enbu/pkg/artifact/nexttrust"
	"github.com/enbu-net/enbu/pkg/signing"
)

func PrepareCandidateMemberCommit(ctx context.Context, source *nexttrust.CandidateFixtureOCIReader, in *nexttrust.CandidateMemberWriterInput, signer signing.Signer, b nexttrust.CandidateCreationBudget) (*nexttrust.CandidateMemberCommitPlan, error) {
	return nexttrust.PrepareCandidateMemberCommit(ctx, source, in, signer, b)
}
