package nexttrust

import (
	"context"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
	"github.com/enbu-net/enbu/pkg/secretmem"
)

// PrepareCandidateIncrementalIssuance stages the same exact bounded
// local wire; a real live bounded predecessor receipt and independently
// verified complete candidate inventory are required.
func PrepareCandidateIncrementalIssuance(ctx context.Context, base *CandidateFixtureReader, initial *CandidateFixtureInput, prior *CandidatePinReceipt, update *CandidateFixtureLocator, plan *CandidateCutPlan, b CandidateBoundedBudget, limit int) (*VerifiedCandidateIssuance, error) {
	if _, err := prior.BoundedValue(); err != nil {
		return nil, err
	}
	pending, err := encodeCandidateIssuance(plan, prior, limit)
	if err != nil {
		return nil, err
	}
	return VerifyRecoveredCandidateIncrementalIssuance(ctx, base, initial, prior, update, pending, b)
}
func VerifyRecoveredCandidateIncrementalIssuance(ctx context.Context, base *CandidateFixtureReader, initial *CandidateFixtureInput, prior *CandidatePinReceipt, update *CandidateFixtureLocator, pending *CandidateIssuance, b CandidateBoundedBudget) (*VerifiedCandidateIssuance, error) {
	if base == nil {
		return nil, artifact.ErrInvalid
	}
	return verifyRecoveredCandidateIncrementalIssuance(ctx, base, initial, prior, update, pending, b)
}
func VerifyRecoveredCandidateIncrementalIssuanceOCI(ctx context.Context, base *CandidateFixtureOCIReader, initial *CandidateFixtureInput, prior *CandidatePinReceipt, update *CandidateFixtureLocator, pending *CandidateIssuance, b CandidateBoundedBudget) (*VerifiedCandidateIssuance, error) {
	if base == nil {
		return nil, artifact.ErrInvalid
	}
	return verifyRecoveredCandidateIncrementalIssuance(ctx, base, initial, prior, update, pending, b)
}
func verifyRecoveredCandidateIncrementalIssuance(ctx context.Context, base candidateFixtureSource, initial *CandidateFixtureInput, prior *CandidatePinReceipt, update *CandidateFixtureLocator, pending *CandidateIssuance, b CandidateBoundedBudget) (*VerifiedCandidateIssuance, error) {
	p, err := prior.BoundedValue()
	if err != nil {
		return nil, err
	}
	if base == nil || initial == nil || update == nil || pending == nil || pending.reader == nil || pending.body.Kind != candidateIssuanceKind || pending.body.Version != 1 || p != pending.body.Prior {
		return nil, artifact.ErrInvalid
	}
	return verifyCandidatePendingInventory(ctx, base, pending, func(source candidateFixtureSource) (nextwire.RecordRef, error) {
		// Pending objects are still an in-memory overlay. Independently
		// verify exact context/inventory but do not mint a pin receipt
		// before actual OCI publication and fresh independent readback.
		return secretmem.Run(func() (nextwire.RecordRef, error) {
			reader, err := source.candidateOperation()
			if err != nil {
				return nextwire.RecordRef{}, err
			}
			s, err := candidateCheckIncrementalSuccessor(ctx, reader, initial, prior, update, &pending.cut, b)
			if err != nil {
				return nextwire.RecordRef{}, err
			}
			defer s.scope.close()
			return s.scope.trust.anchor.ref, nil
		})
	})
}
