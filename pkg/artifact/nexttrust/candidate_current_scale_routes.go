package nexttrust

import (
	"maps"

	"github.com/enbu-net/enbu/pkg/artifact"
)

// CurrentCandidateScaleRouteBindings compacts only the repeated local
// retained hint maps for an exact opaque *current* authority receipt.
// Every actual immutable owner root remains declared, in verified chain
// order. The latest retained hints remain exactly as supplied; all prior
// hint maps are omitted. This is not provider observation, an authenticated
// owner directory, permission to delete anything, or a full-history replay
// witness. Selected future reads still independently fetch and check the
// exact owning descriptor and object. To replay older states reconstruct
// their own route context from known exact verified roots.
func CurrentCandidateScaleRouteBindings(base *CandidateDeltaFixtureReader, prior *CandidateScaleAuthorityReceipt) ([]CandidateDeltaControlBinding, error) {
	if base == nil || !prior.valid() {
		return nil, artifact.ErrInvalid
	}
	proof := prior.proof
	if err := candidateValidateScaleRoutes(base, proof, nil); err != nil {
		return nil, err
	}
	out := make([]CandidateDeltaControlBinding, len(proof.owners))
	for i := range proof.owners {
		loc := &proof.owners[i]
		old := base.byFull[*loc]
		out[i] = CandidateDeltaControlBinding{Full: old.Full, Owned: old.Owned}
		if *loc == proof.cut.Anchor {
			out[i].Retained = maps.Clone(old.Retained)
		}
	}
	return out, nil
}
