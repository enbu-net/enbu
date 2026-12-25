package nexttrust

import (
	"context"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
	"github.com/enbu-net/enbu/pkg/secretmem"
	"github.com/enbu-net/enbu/pkg/signing"
)

// PrepareCandidateIncrementalUpdate uses the live opaque predecessor
// proof, actual exact latest Snapshot, and current full selected material.
// No previous Commit replay or history read is needed for a direct update.
func PrepareCandidateIncrementalUpdate(ctx context.Context, source *CandidateFixtureReader, initial *CandidateFixtureInput, prior *CandidatePinReceipt, signer signing.Signer, req *CandidateUpdateInput, b *CandidateBoundedAuthorBudget) (*CandidateCreationPlan, error) {
	if source == nil || signer == nil || req == nil {
		return nil, artifact.ErrInvalid
	}
	if !b.valid() || len(req.Value.Data) > b.MaxMaterialBytes || len(req.Value.Data) > b.MaxPlanBytes {
		return nil, nextwire.ErrPayloadBudget
	}
	return secretmem.Run(func() (*CandidateCreationPlan, error) {
		reader, err := source.candidateOperation()
		if err != nil {
			return nil, err
		}
		s, err := candidateOpenIncremental(ctx, reader, initial, prior, b.Sequence, candidateIncrementalData)
		if err != nil {
			return nil, err
		}
		defer s.scope.close()
		if len(s.anchors)-1 >= b.Sequence.MaxCuts {
			return nil, nextwire.ErrPayloadBudget
		}
		if _, err := s.readIncrementalCurrent(ctx); err != nil {
			return nil, err
		}
		return s.authorUpdate(ctx, signer, req, b)
	})
}

// PrepareCandidateIncrementalCut uses the exact live previous proof and
// reopens the actual signed previous Snapshot and history index. It
// fetches each old ciphertext page for the new root without repeated
// decryption. The direct opaque update's new material is fully checked;
// prior material was verified by the receipt, not rechecked here.
func PrepareCandidateIncrementalCut(ctx context.Context, source *CandidateFixtureReader, initial *CandidateFixtureInput, prior *CandidatePinReceipt, update *CandidateFixtureLocator, signer signing.Signer, b *CandidateBoundedAuthorBudget) (*CandidateCutPlan, error) {
	if source == nil || update == nil || signer == nil {
		return nil, artifact.ErrInvalid
	}
	if !b.valid() {
		return nil, nextwire.ErrPayloadBudget
	}
	return secretmem.Run(func() (*CandidateCutPlan, error) {
		reader, err := source.candidateOperation()
		if err != nil {
			return nil, err
		}
		s, err := candidateOpenIncremental(ctx, reader, initial, prior, b.Sequence, candidateIncrementalCarry)
		if err != nil {
			return nil, err
		}
		defer s.scope.close()
		return s.authorCut(ctx, reader, update, signer, b)
	})
}
