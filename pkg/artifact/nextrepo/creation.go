package nextrepo

import (
	"context"

	"github.com/enbu-net/enbu/pkg/artifact/nexttrust"
	"github.com/enbu-net/enbu/pkg/signing"
)

// PrepareCandidateCreation stages one fresh creation in an actual local
// verified initial scope. Authorization/key opening stays inside the
// nexttrust boundary; the plan contains only signed/ciphertext bytes.
func PrepareCandidateCreation(ctx context.Context, source *nexttrust.CandidateFixtureReader, initial *nexttrust.CandidateFixtureInput, signer signing.Signer, request *nexttrust.CandidateCreationInput, budget nexttrust.CandidateCreationBudget) (*nexttrust.CandidateCreationPlan, error) {
	return nexttrust.PrepareCandidateFixtureCreation(ctx, source, initial, signer, request, budget)
}
