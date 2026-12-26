package nextrepo

import (
	"context"

	"github.com/enbu-net/enbu/pkg/artifact/nexttrust"
	"github.com/enbu-net/enbu/pkg/signing"
)

func PrepareCandidateMemberCommit(ctx context.Context, source *nexttrust.CandidateFixtureOCIReader, in *nexttrust.CandidateMemberWriterInput, signer signing.Signer, b nexttrust.CandidateCreationBudget) (*nexttrust.CandidateMemberCommitPlan, error) {
	return nexttrust.PrepareCandidateMemberCommit(ctx, source, in, signer, b)
}

// PrepareCandidateScaleMemberCommit creates only the candidate writer
// plan using the member's own identity, not any authority secret.
func PrepareCandidateScaleMemberCommit(ctx context.Context, source *nexttrust.CandidateDeltaFixtureReader, in *nexttrust.CandidateScaleMemberWriterInput, signer signing.Signer, b nexttrust.CandidateCreationBudget) (*nexttrust.CandidateMemberCommitPlan, error) {
	return nexttrust.PrepareCandidateScaleMemberCommit(ctx, source, in, signer, b)
}
