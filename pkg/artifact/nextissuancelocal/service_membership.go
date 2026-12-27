package nextissuancelocal

import (
	"context"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/nexttrust"
)

func (s *Service) BeginMembership(ctx context.Context, plan *nexttrust.VerifiedCandidateIssuance, initial *nexttrust.CandidateFixtureInput, coverage *nexttrust.CandidateFixtureLocator, prior *nexttrust.CandidatePinReceipt, change *nexttrust.CandidateMembershipChange, b nexttrust.CandidateFixtureBudget, expected uint64) (*CandidateIssuanceCompletion, error) {
	step, err := s.membershipStep(initial, coverage, prior, change, b)
	if err != nil {
		return nil, err
	}
	return s.begin(ctx, plan, step, expected)
}
func (s *Service) ResumeMembership(ctx context.Context, initial *nexttrust.CandidateFixtureInput, coverage *nexttrust.CandidateFixtureLocator, prior *nexttrust.CandidatePinReceipt, change *nexttrust.CandidateMembershipChange, b nexttrust.CandidateFixtureBudget, expected uint64) (*CandidateIssuanceCompletion, error) {
	step, err := s.membershipStep(initial, coverage, prior, change, b)
	if err != nil {
		return nil, err
	}
	return s.readAndResume(ctx, step, expected)
}
func (s *Service) membershipStep(initial *nexttrust.CandidateFixtureInput, coverage *nexttrust.CandidateFixtureLocator, prior *nexttrust.CandidatePinReceipt, change *nexttrust.CandidateMembershipChange, b nexttrust.CandidateFixtureBudget) (issuanceStep, error) {
	if s == nil || initial == nil || coverage == nil || change == nil {
		return issuanceStep{}, artifact.ErrInvalid
	}
	v, err := prior.Value()
	if err != nil {
		return issuanceStep{}, err
	}
	if v.Sequence > 0 {
		if _, err = prior.MembershipValue(); err != nil {
			return issuanceStep{}, err
		}
	}
	return issuanceStep{prior: v.Sequence, priorValue: &v, baseRoots: len(s.base),
		reverify: func(ctx context.Context, reader *nexttrust.CandidateFixtureOCIReader, pending *nexttrust.CandidateIssuance) (*nexttrust.VerifiedCandidateIssuance, error) {
			return nexttrust.VerifyRecoveredCandidateMembershipIssuanceOCI(ctx, reader, initial, coverage, prior, change, pending, b)
		},
		pin: func(ctx context.Context, reader *nexttrust.CandidateFixtureOCIReader, cut *nexttrust.CandidateFixtureCut) (*nexttrust.CandidatePinReceipt, error) {
			return nexttrust.VerifyCandidateMembershipPin(ctx, reader, initial, coverage, prior, change, cut, b)
		},
	}, nil
}
