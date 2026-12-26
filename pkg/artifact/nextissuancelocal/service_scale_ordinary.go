package nextissuancelocal

import (
	"context"
	"maps"
	"slices"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/nexttrust"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
)

// ScaleOrdinaryContext is an isolated local candidate unchanged-key
// Cut. Original exact selected set and independently established prior
// receipt are required for both Begin and Resume.
type ScaleOrdinaryContext struct {
	Initial     *nexttrust.CandidateFixtureInput
	Prior       *nexttrust.CandidateScaleAuthorityReceipt
	Commits     []nexttrust.CandidateFixtureLocator
	PriorRoutes []nexttrust.CandidateDeltaControlBinding
	Retained    nexttrust.CandidateScaleRetainedRoutes
	MaxRoutes   int
}

func (s *Service) BeginScaleOrdinary(ctx context.Context, plan *nexttrust.VerifiedCandidateIssuance, in *ScaleOrdinaryContext, b nexttrust.CandidateFixtureBudget, expected uint64) (*CandidateIssuanceCompletion, error) {
	if in == nil {
		return nil, artifact.ErrInvalid
	}
	// Bound and snapshot the exact selected set before both closure
	// construction and inexpensive prepared-selection preflight.
	if len(in.Commits) > b.Replay.MaxCommits || len(in.Commits) > 4096 {
		return nil, nextwire.ErrPayloadBudget
	}
	local := *in
	local.Commits = slices.Clone(in.Commits)
	step, err := s.scaleOrdinaryStep(&local, b)
	if err != nil {
		return nil, err
	}
	if err = nexttrust.CheckPreparedScaleOrdinarySelection(plan, local.Commits, local.Prior, b.Replay); err != nil {
		return nil, err
	}
	return s.begin(ctx, plan, step, expected)
}
func (s *Service) ResumeScaleOrdinary(ctx context.Context, in *ScaleOrdinaryContext, b nexttrust.CandidateFixtureBudget, expected uint64) (*CandidateIssuanceCompletion, error) {
	step, err := s.scaleOrdinaryStep(in, b)
	if err != nil {
		return nil, err
	}
	return s.readAndResume(ctx, step, expected)
}

func (s *Service) scaleOrdinaryStep(in *ScaleOrdinaryContext, b nexttrust.CandidateFixtureBudget) (issuanceStep, error) {
	if s == nil || in == nil || in.Initial == nil || in.Prior == nil || in.MaxRoutes < 0 {
		return issuanceStep{}, artifact.ErrInvalid
	}
	// The v5 ordinary candidate has not yet been integrated with signed
	// or routed checkpoint stores. Fail before staging or reading outbox.
	if s.signed || s.routed != nil {
		return issuanceStep{}, nexttrust.ErrHandoverUnsupported
	}
	if err := in.Prior.CheckPathMode(in.Initial.PathMode); err != nil {
		return issuanceStep{}, err
	}
	if err := nexttrust.CheckCandidateScaleRouteBudget(in.PriorRoutes, in.Retained, in.MaxRoutes, s.publication.Roots.MaxRoots); err != nil {
		return issuanceStep{}, err
	}
	if len(in.Commits) > b.Replay.MaxCommits || len(in.Commits) > 4096 {
		return issuanceStep{}, nextwire.ErrPayloadBudget
	}
	if len(in.Commits) == 0 {
		return issuanceStep{}, nexttrust.ErrHandoverUnsupported
	}
	prior, err := in.Prior.Value()
	if err != nil {
		return issuanceStep{}, err
	}
	initial := *in.Initial
	commits := slices.Clone(in.Commits)
	routes := slices.Clone(in.PriorRoutes)
	for i := range routes {
		routes[i].Retained = maps.Clone(routes[i].Retained)
	}
	retained := maps.Clone(in.Retained)
	proof := in.Prior
	maxRoutes := in.MaxRoutes
	return issuanceStep{scale: true, prior: prior.Sequence, priorValue: &prior, baseRoots: len(s.base),
		reverify: func(ctx context.Context, r *nexttrust.CandidateFixtureOCIReader, pending *nexttrust.CandidateIssuance) (*nexttrust.VerifiedCandidateIssuance, error) {
			delta, err := nexttrust.NewCandidateDeltaFixtureReader(r, routes, maxRoutes)
			if err != nil {
				return nil, err
			}
			return nexttrust.VerifyRecoveredCandidateScaleOrdinaryIssuance(ctx, delta, &initial, proof, commits, pending, retained, b)
		},
		pin: func(ctx context.Context, r *nexttrust.CandidateFixtureOCIReader, cut *nexttrust.CandidateFixtureCut) (*nexttrust.CandidatePinReceipt, error) {
			delta, err := candidateScaleReadbackDelta(r, routes, retained, cut, maxRoutes)
			if err != nil {
				return nil, err
			}
			receipt, _, err := nexttrust.VerifyCandidatePublishedScaleOrdinaryCut(ctx, delta, &initial, proof, commits, cut, b)
			return receipt, err
		}}, nil
}
