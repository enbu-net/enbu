package nextissuancelocal

import (
	"context"
	"maps"
	"slices"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/nexttrust"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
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
	step, err := s.scaleAdmissionStep(in, nil, b)
	if err != nil {
		return nil, err
	}
	if err := nexttrust.CheckPreparedScaleAdmissionSelection(p, in.Admission, in.Prior); err != nil {
		return nil, err
	}
	return s.begin(ctx, p, step, expected)
}
func (s *Service) ResumeScaleAdmission(ctx context.Context, in *ScaleAdmissionContext, b nexttrust.CandidateFixtureBudget, expected uint64) (*CandidateIssuanceCompletion, error) {
	step, err := s.scaleAdmissionStep(in, nil, b)
	if err != nil {
		return nil, err
	}
	return s.readAndResume(ctx, step, expected)
}

// ScaleDeviceAdmissionContext selects an existing active person/device
// explicitly. Base.Admission must be nil to avoid ambiguous operations.
type ScaleDeviceAdmissionContext struct {
	Base      ScaleAdmissionContext
	Admission *nexttrust.CandidateScaleDeviceAdmissionInput
}

func (s *Service) BeginScaleDeviceAdmission(ctx context.Context, p *nexttrust.VerifiedCandidateIssuance, in *ScaleDeviceAdmissionContext, b nexttrust.CandidateFixtureBudget, expected uint64) (*CandidateIssuanceCompletion, error) {
	step, err := s.scaleDeviceAdmissionStep(in, b)
	if err != nil {
		return nil, err
	}
	if err := nexttrust.CheckPreparedScaleDeviceAdmissionSelection(p, in.Admission, in.Base.Prior); err != nil {
		return nil, err
	}
	return s.begin(ctx, p, step, expected)
}
func (s *Service) ResumeScaleDeviceAdmission(ctx context.Context, in *ScaleDeviceAdmissionContext, b nexttrust.CandidateFixtureBudget, expected uint64) (*CandidateIssuanceCompletion, error) {
	step, err := s.scaleDeviceAdmissionStep(in, b)
	if err != nil {
		return nil, err
	}
	return s.readAndResume(ctx, step, expected)
}
func (s *Service) scaleDeviceAdmissionStep(in *ScaleDeviceAdmissionContext, b nexttrust.CandidateFixtureBudget) (issuanceStep, error) {
	if in == nil || in.Admission == nil || in.Base.Admission != nil {
		return issuanceStep{}, artifact.ErrInvalid
	}
	base := in.Base
	base.Admission = &in.Admission.Admission
	device := *in.Admission
	device.Admission.Commits = slices.Clone(device.Admission.Commits)
	return s.scaleAdmissionStep(&base, &device, b)
}
func (s *Service) scaleAdmissionStep(in *ScaleAdmissionContext, device *nexttrust.CandidateScaleDeviceAdmissionInput, b nexttrust.CandidateFixtureBudget) (issuanceStep, error) {
	if s == nil || in == nil || in.Initial == nil || in.Admission == nil || in.Prior == nil || in.MaxRoutes < 0 {
		return issuanceStep{}, artifact.ErrInvalid
	}
	if err := s.checkScaleAdmissionMode(in); err != nil {
		return issuanceStep{}, err
	}
	if err := nexttrust.CheckCandidateScaleRouteBudget(in.PriorRoutes, in.Retained, in.MaxRoutes, s.publication.Roots.MaxRoots); err != nil {
		return issuanceStep{}, err
	}
	if err := scaleAdmissionCommitBudget(len(in.Admission.Commits), device != nil, b.Replay); err != nil {
		return issuanceStep{}, err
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
	return issuanceStep{scale: true, prior: prior.Sequence, priorValue: &prior, baseRoots: len(s.base),
		reverify: func(ctx context.Context, r *nexttrust.CandidateFixtureOCIReader, pending *nexttrust.CandidateIssuance) (*nexttrust.VerifiedCandidateIssuance, error) {
			delta, err := nexttrust.NewCandidateDeltaFixtureReader(r, routes, maxRoutes)
			if err != nil {
				return nil, err
			}
			if device != nil {
				return nexttrust.VerifyRecoveredCandidateScaleDeviceAdmissionIssuance(ctx, delta, &initial, proof, device, pending, retained, b)
			}
			return nexttrust.VerifyRecoveredCandidateScaleAdmissionIssuance(ctx, delta, &initial, proof, &admission, pending, retained, b)
		},
		pin: func(ctx context.Context, r *nexttrust.CandidateFixtureOCIReader, cut *nexttrust.CandidateFixtureCut) (*nexttrust.CandidatePinReceipt, error) {
			delta, err := candidateScaleReadbackDelta(r, routes, retained, cut, maxRoutes)
			if err != nil {
				return nil, err
			}
			if device != nil {
				receipt, _, err := nexttrust.VerifyCandidatePublishedScaleDeviceAdmission(ctx, delta, &initial, proof, device, cut, b)
				return receipt, err
			}
			receipt, _, err := nexttrust.VerifyCandidatePublishedScaleAdmission(ctx, delta, &initial, proof, &admission, cut, b)
			return receipt, err
		},
		routed: func(ctx context.Context, r *nexttrust.CandidateFixtureOCIReader, cut *nexttrust.CandidateFixtureCut, req *nexttrust.CandidateRoutedCheckpointPreparation) (*nexttrust.CandidateRoutedPublication, error) {
			delta, err := candidateScaleReadbackDelta(r, routes, retained, cut, maxRoutes)
			if err != nil {
				return nil, err
			}
			if device != nil {
				return nexttrust.VerifyAndPrepareCandidateRoutedScaleDeviceAdmission(ctx, delta, &initial, proof, device, cut, b, req)
			}
			return nexttrust.VerifyAndPrepareCandidateRoutedScaleAdmission(ctx, delta, &initial, proof, &admission, cut, b, req)
		}}, nil
}
func (s *Service) checkScaleAdmissionMode(in *ScaleAdmissionContext) error {
	if err := in.Prior.CheckPathMode(in.Initial.PathMode); err != nil {
		return err
	}
	if (s.signed || s.routed != nil) && in.Initial.PathMode != nexttrust.CandidateFixtureDirectPath {
		return nexttrust.ErrHandoverUnsupported
	}
	return nil
}

func candidateScaleReadbackDelta(r *nexttrust.CandidateFixtureOCIReader, routes []nexttrust.CandidateDeltaControlBinding, retained nexttrust.CandidateScaleRetainedRoutes, cut *nexttrust.CandidateFixtureCut, maxRoutes int) (*nexttrust.CandidateDeltaFixtureReader, error) {
	all := append(slices.Clone(routes), nexttrust.CandidateDeltaControlBinding{Full: cut.Anchor, Owned: cut.Anchor, Retained: retained})
	return nexttrust.NewCandidateDeltaFixtureReader(r, all, maxRoutes)
}

func scaleAdmissionCommitBudget(n int, device bool, b nexttrust.ReplayBudget) error {
	if n > b.MaxCommits {
		return nextwire.ErrPayloadBudget
	}
	if device && n > 1 {
		return nexttrust.ErrHandoverUnsupported
	}
	return nil
}
