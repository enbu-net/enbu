package nexttrust

import (
	"context"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
	"github.com/enbu-net/enbu/pkg/secretmem"
)

// CandidateMembershipIssuance stages exact candidate roots only after
// independent authority-side proof. Recovery must receive the original
// explicit approved operation in memory; the pending bytes contain no
// raw owner/member key or plaintext approved name and cannot authorize
// a different intent on their own.
func PrepareCandidateMembershipIssuance(ctx context.Context, base *CandidateFixtureReader, initial *CandidateFixtureInput, coverage *CandidateFixtureLocator, prior *CandidatePinReceipt, change *CandidateMembershipChange, plan *CandidateCutPlan, b CandidateFixtureBudget, limit int) (*VerifiedCandidateIssuance, error) {
	if base == nil {
		return nil, artifact.ErrInvalid
	}
	pending, err := encodeCandidateMembershipIssuance(plan, prior, limit)
	if err != nil {
		return nil, err
	}
	return verifyRecoveredMembershipIssuance(ctx, base, initial, coverage, prior, change, pending, b)
}
func VerifyRecoveredCandidateMembershipIssuanceOCI(ctx context.Context, base *CandidateFixtureOCIReader, initial *CandidateFixtureInput, coverage *CandidateFixtureLocator, prior *CandidatePinReceipt, change *CandidateMembershipChange, pending *CandidateIssuance, b CandidateFixtureBudget) (*VerifiedCandidateIssuance, error) {
	if base == nil {
		return nil, artifact.ErrInvalid
	}
	return verifyRecoveredMembershipIssuance(ctx, base, initial, coverage, prior, change, pending, b)
}
func verifyRecoveredMembershipIssuance(ctx context.Context, base candidateFixtureSource, initial *CandidateFixtureInput, coverage *CandidateFixtureLocator, prior *CandidatePinReceipt, change *CandidateMembershipChange, pending *CandidateIssuance, b CandidateFixtureBudget) (*VerifiedCandidateIssuance, error) {
	if initial == nil || coverage == nil || change == nil || !prior.valid() || pending == nil || pending.reader == nil || pending.body.Kind != candidateMembershipIssuanceKind || pending.body.Version != 2 || prior.value != pending.body.Prior {
		return nil, artifact.ErrInvalid
	}
	return verifyCandidatePendingInventory(ctx, base, pending, func(source candidateFixtureSource) (nextwire.RecordRef, error) {
		return secretmem.Run(func() (nextwire.RecordRef, error) {
			reader, err := source.candidateOperation()
			if err != nil {
				return nextwire.RecordRef{}, err
			}
			old, err := candidateOpenMembershipPrior(ctx, reader, initial, coverage, prior, b)
			if err != nil {
				return nextwire.RecordRef{}, err
			}
			defer old.scope.close()
			next, err := candidateCheckMembershipStep(ctx, reader, old, initial, change, &pending.cut, b)
			if err != nil {
				return nextwire.RecordRef{}, err
			}
			defer next.scope.close()
			return next.scope.trust.anchor.ref, nil
		})
	})
}
