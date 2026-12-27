package nextissuancelocal

import (
	"context"
	"maps"
	"slices"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/nexttrust"
)

// ScaleAdmissionContext is an isolated loopback candidate operation.
// Explicit owner hints are bounded and independently checked, not a
// durable owner index. The prior authority proof must be actual and
// live; after process loss independently reconstruct it from signed
// roots before recovery. Original approval is not stored as plaintext.
type ScaleAdmissionContext struct {
	Initial     *nexttrust.CandidateFixtureInput
	Prior       *nexttrust.CandidateScaleAuthorityReceipt
	Admission   *nexttrust.CandidateScaleAdmissionInput
	PriorRoutes []nexttrust.CandidateDeltaControlBinding
	Retained    nexttrust.CandidateScaleRetainedRoutes
	MaxRoutes   int
}

func (s *Service) BeginScaleAdmission(ctx context.Context, p *nexttrust.VerifiedCandidateIssuance, in *ScaleAdmissionContext, b nexttrust.CandidateFixtureBudget, expected uint64) (*CandidateIssuanceCompletion, error) {
	step, err := s.scaleAdmissionStep(in, b)
	if err != nil {
		return nil, err
	}
	return s.begin(ctx, p, step, expected)
}
func (s *Service) ResumeScaleAdmission(ctx context.Context, in *ScaleAdmissionContext, b nexttrust.CandidateFixtureBudget, expected uint64) (*CandidateIssuanceCompletion, error) {
	step, err := s.scaleAdmissionStep(in, b)
	if err != nil {
		return nil, err
	}
	return s.readAndResume(ctx, step, expected)
}
func (s *Service) scaleAdmissionStep(in *ScaleAdmissionContext, b nexttrust.CandidateFixtureBudget) (issuanceStep, error) {
	if s == nil || in == nil || in.Initial == nil || in.Admission == nil || in.Prior == nil || in.MaxRoutes < 0 {
		return issuanceStep{}, artifact.ErrInvalid
	}
	if err := nexttrust.CheckCandidateScaleRouteBudget(in.PriorRoutes, in.Retained, in.MaxRoutes, s.publication.Roots.MaxRoots); err != nil {
		return issuanceStep{}, err
	}
	if len(in.Admission.Commits) > 1 {
		return issuanceStep{}, nexttrust.ErrHandoverUnsupported
	}
	prior, err := in.Prior.Value()
	if err != nil {
		return issuanceStep{}, err
	}
	initial := *in.Initial
	admission := *in.Admission
	admission.Commits = slices.Clone(in.Admission.Commits)
	routes := slices.Clone(in.PriorRoutes)
	for i := range routes {
		routes[i].Retained = maps.Clone(routes[i].Retained)
	}
	retained := maps.Clone(in.Retained)
	proof := in.Prior
	maxRoutes := in.MaxRoutes
	return issuanceStep{prior: prior.Sequence, priorValue: &prior, baseRoots: len(s.base),
		reverify: func(ctx context.Context, r *nexttrust.CandidateFixtureOCIReader, pending *nexttrust.CandidateIssuance) (*nexttrust.VerifiedCandidateIssuance, error) {
			delta, err := nexttrust.NewCandidateDeltaFixtureReader(r, routes, maxRoutes)
			if err != nil {
				return nil, err
			}
			return nexttrust.VerifyRecoveredCandidateScaleAdmissionIssuance(ctx, delta, &initial, proof, &admission, pending, retained, b)
		},
		pin: func(ctx context.Context, r *nexttrust.CandidateFixtureOCIReader, cut *nexttrust.CandidateFixtureCut) (*nexttrust.CandidatePinReceipt, error) {
			all := append(slices.Clone(routes), nexttrust.CandidateDeltaControlBinding{Full: cut.Anchor, Owned: cut.Anchor, Retained: retained})
			delta, err := nexttrust.NewCandidateDeltaFixtureReader(r, all, maxRoutes)
			if err != nil {
				return nil, err
			}
			receipt, _, err := nexttrust.VerifyCandidatePublishedScaleAdmission(ctx, delta, &initial, proof, &admission, cut, b)
			return receipt, err
		}}, nil
}
