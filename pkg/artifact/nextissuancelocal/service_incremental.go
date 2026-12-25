package nextissuancelocal

import (
	"context"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/nexttrust"
)

// BeginIncremental and ResumeIncremental reuse the same exact outbox,
// ordered publication and local CAS transaction at an arbitrary supported
// bounded successor. A newly reconstructed live full-audit receipt is
// required after restart; the persisted pin alone does not suffice.
func (s *Service) BeginIncremental(ctx context.Context, plan *nexttrust.VerifiedCandidateIssuance, initial *nexttrust.CandidateFixtureInput, prior *nexttrust.CandidatePinReceipt, update *nexttrust.CandidateFixtureLocator, b nexttrust.CandidateBoundedBudget, expected uint64) (*CandidateIssuanceCompletion, error) {
	step, err := incrementalStep(initial, prior, update, b)
	if err != nil {
		return nil, err
	}
	return s.begin(ctx, plan, step, expected)
}
func (s *Service) ResumeIncremental(ctx context.Context, initial *nexttrust.CandidateFixtureInput, prior *nexttrust.CandidatePinReceipt, update *nexttrust.CandidateFixtureLocator, b nexttrust.CandidateBoundedBudget, expected uint64) (*CandidateIssuanceCompletion, error) {
	step, err := incrementalStep(initial, prior, update, b)
	if err != nil {
		return nil, err
	}
	return s.readAndResume(ctx, step, expected)
}
func incrementalStep(initial *nexttrust.CandidateFixtureInput, prior *nexttrust.CandidatePinReceipt, update *nexttrust.CandidateFixtureLocator, b nexttrust.CandidateBoundedBudget) (issuanceStep, error) {
	if initial == nil || update == nil {
		return issuanceStep{}, artifact.ErrInvalid
	}
	v, err := prior.BoundedValue()
	if err != nil {
		return issuanceStep{}, err
	}
	return issuanceStep{prior: v.Sequence, priorValue: &v, baseRoots: 7,
		reverify: func(ctx context.Context, reader *nexttrust.CandidateFixtureOCIReader, pending *nexttrust.CandidateIssuance) (*nexttrust.VerifiedCandidateIssuance, error) {
			return nexttrust.VerifyRecoveredCandidateIncrementalIssuanceOCI(ctx, reader, initial, prior, update, pending, b)
		},
		pin: func(ctx context.Context, reader *nexttrust.CandidateFixtureOCIReader, cut *nexttrust.CandidateFixtureCut) (*nexttrust.CandidatePinReceipt, error) {
			return nexttrust.VerifyCandidateIncrementalPin(ctx, reader, initial, prior, update, cut, b)
		},
	}, nil
}
