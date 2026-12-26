package nextissuancelocal

import (
	"context"

	"github.com/enbu-net/enbu/pkg/artifact/nexttrust"
)

type issuanceStep struct {
	scale      bool
	prior      uint64
	priorValue *nexttrust.CandidatePinValue
	baseRoots  int
	reverify   func(context.Context, *nexttrust.CandidateFixtureOCIReader, *nexttrust.CandidateIssuance) (*nexttrust.VerifiedCandidateIssuance, error)
	pin        func(context.Context, *nexttrust.CandidateFixtureOCIReader, *nexttrust.CandidateFixtureCut) (*nexttrust.CandidatePinReceipt, error)
	routed     func(context.Context, *nexttrust.CandidateFixtureOCIReader, *nexttrust.CandidateFixtureCut, *nexttrust.CandidateRoutedCheckpointPreparation) (*nexttrust.CandidateRoutedPublication, error)
}

func firstStep(input *nexttrust.CandidateFirstCutInput, b nexttrust.CandidateFixtureBudget) issuanceStep {
	return issuanceStep{prior: 0, baseRoots: 6,
		reverify: func(ctx context.Context, reader *nexttrust.CandidateFixtureOCIReader, pending *nexttrust.CandidateIssuance) (*nexttrust.VerifiedCandidateIssuance, error) {
			prior, err := nexttrust.VerifyCandidateGenesisPin(ctx, reader, &input.Initial, &input.InitialCoverage, b)
			if err != nil {
				return nil, err
			}
			return nexttrust.VerifyRecoveredCandidateIssuanceOCI(ctx, reader, input, pending, prior, b)
		},
		pin: func(ctx context.Context, reader *nexttrust.CandidateFixtureOCIReader, cut *nexttrust.CandidateFixtureCut) (*nexttrust.CandidatePinReceipt, error) {
			return nexttrust.VerifyCandidateFirstCutPin(ctx, reader, input, cut, b)
		},
	}
}
func secondStep(input *nexttrust.CandidateSecondCutInput, b nexttrust.CandidateFixtureBudget) issuanceStep {
	return issuanceStep{prior: 1, baseRoots: 10,
		reverify: func(ctx context.Context, reader *nexttrust.CandidateFixtureOCIReader, pending *nexttrust.CandidateIssuance) (*nexttrust.VerifiedCandidateIssuance, error) {
			prior, err := nexttrust.VerifyCandidateFirstCutPin(ctx, reader, &input.Context.First, &input.Context.Previous, b)
			if err != nil {
				return nil, err
			}
			return nexttrust.VerifyRecoveredCandidateSecondIssuanceOCI(ctx, reader, input, pending, prior, b)
		},
		pin: func(ctx context.Context, reader *nexttrust.CandidateFixtureOCIReader, cut *nexttrust.CandidateFixtureCut) (*nexttrust.CandidatePinReceipt, error) {
			return nexttrust.VerifyCandidateSecondCutPin(ctx, reader, input, cut, b)
		},
	}
}
