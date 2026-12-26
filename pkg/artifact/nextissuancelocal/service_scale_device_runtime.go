package nextissuancelocal

import (
	"context"
	"slices"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/nexttrust"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
	"github.com/enbu-net/enbu/pkg/signing"
)

// Explicit local same-person runtime: device selection and derived owner
// hints are bound to the actual prior pin, never passed through a UI
// storage locator form. No production provider or durable owner directory.
func (s *ScaleStatusSession) scaleOperation(ctx context.Context) (*ScaleWorkspaceAccess, *nexttrust.CandidateDeltaFixtureReader, error) {
	access, err := s.runtimeAccess(ctx)
	if err != nil {
		return nil, nil, err
	}
	base, err := s.service.reader(s.service.base)
	if err != nil {
		return nil, nil, err
	}
	delta, err := nexttrust.NewCandidateDeltaFixtureReader(base, access.PriorRoutes, access.MaxRoutes)
	if err != nil {
		return nil, nil, err
	}
	return access, delta, nil
}
func (s *ScaleStatusSession) requireCurrentPin(access *ScaleWorkspaceAccess, ctx context.Context) (*nexttrust.CandidatePinState, error) {
	want, err := access.Prior.Value()
	if err != nil {
		return nil, err
	}
	local, err := s.service.store.Read(ctx)
	if err != nil {
		return nil, err
	}
	if local.Value != want {
		return nil, nexttrust.ErrCandidatePinLink
	}
	return local, nil
}
func (s *ScaleStatusSession) SelectExistingDevice(ctx context.Context, device nextwire.DeviceID) (*nexttrust.CandidateExistingDeviceSelection, error) {
	access, delta, err := s.scaleOperation(ctx)
	if err != nil {
		return nil, err
	}
	local, err := s.requireCurrentPin(access, ctx)
	if err != nil {
		return nil, err
	}
	selection, err := nexttrust.SelectCandidateExistingDevice(ctx, delta, access.Initial, access.Prior, device, s.budget)
	if err != nil {
		return nil, err
	}
	now, err := s.requireCurrentPin(access, ctx)
	if err != nil {
		return nil, err
	}
	if *now != *local {
		return nil, nexttrust.ErrCandidatePinGeneration
	}
	return selection, nil
}

// PreparedScaleDeviceAdmission retains only verified encrypted pending
// bytes and original selection; no private identity or signer.
type PreparedScaleDeviceAdmission struct {
	issuance *nexttrust.VerifiedCandidateIssuance
	input    nexttrust.CandidateScaleDeviceAdmissionInput
}

func (s *ScaleStatusSession) PrepareDeviceAdmission(ctx context.Context, input *nexttrust.CandidateScaleDeviceAdmissionInput, signer signing.Signer, b nexttrust.CandidateFirstCutBudget, maxRetained, pendingLimit int) (*PreparedScaleDeviceAdmission, error) {
	access, delta, err := s.scaleOperation(ctx)
	if err != nil {
		return nil, err
	}
	if len(s.service.base)+3 > s.service.publication.Roots.MaxRoots {
		return nil, nextwire.ErrPayloadBudget
	}
	if _, err = s.requireCurrentPin(access, ctx); err != nil {
		return nil, err
	}
	plan, err := nexttrust.PrepareCandidateScaleDeviceAdmission(ctx, delta, access.Initial, access.Prior, input, signer, b)
	if err != nil {
		return nil, err
	}
	retained, err := nexttrust.DeriveCandidateScaleDevicePlanRoutes(ctx, delta, access.Prior, plan, maxRetained)
	if err != nil {
		return nil, err
	}
	verified, err := nexttrust.PrepareCandidateScaleDeviceAdmissionIssuance(ctx, delta, access.Initial, access.Prior, input, plan, retained, b.Fixture, pendingLimit)
	if err != nil {
		return nil, err
	}
	intent := *input
	intent.Admission.Commits = slices.Clone(intent.Admission.Commits)
	return &PreparedScaleDeviceAdmission{issuance: verified, input: intent}, nil
}
func candidateDerivedDeviceContext(access *ScaleWorkspaceAccess, input *nexttrust.CandidateScaleDeviceAdmissionInput, retained nexttrust.CandidateScaleRetainedRoutes, maxRoots int) (*ScaleDeviceAdmissionContext, error) {
	n := len(retained)
	for i := range access.PriorRoutes {
		r := &access.PriorRoutes[i]
		if len(r.Retained) > 1<<20-n {
			return nil, nextwire.ErrPayloadBudget
		}
		n += len(r.Retained)
	}
	if err := nexttrust.CheckCandidateScaleRouteBudget(access.PriorRoutes, retained, n, maxRoots); err != nil {
		return nil, err
	}
	return &ScaleDeviceAdmissionContext{Base: ScaleAdmissionContext{Initial: access.Initial, Prior: access.Prior, PriorRoutes: access.PriorRoutes, Retained: retained, MaxRoutes: n}, Admission: input}, nil
}

// ScaleDeviceRuntimeCompletion advances a local runtime only from
// verified actual publication/readback. Next uses the exact new owner
// routes internally; UI or caller does not assemble the route map.
type ScaleDeviceRuntimeCompletion struct {
	*CandidateIssuanceCompletion
	Next *ScaleStatusSession
}

func (s *ScaleStatusSession) completeDeviceRuntime(req *ScaleDeviceAdmissionContext, result *CandidateIssuanceCompletion) (*ScaleDeviceRuntimeCompletion, error) {
	if result == nil || result.Receipt == nil {
		return nil, artifact.ErrInvalid
	}
	proof, err := result.Receipt.ScaleAuthority()
	if err != nil {
		return nil, err
	}
	// The base and new descriptor bindings were independently checked
	// by Service.resume before it committed the pin. Reuse that exact
	// immutable binding set, not an externally supplied map.
	newService := *s.service
	newService.base = slices.Clone(result.verifiedBindings)
	access := s.access
	access.Prior = proof
	access.PriorRoutes = append(slices.Clone(req.Base.PriorRoutes), nexttrust.CandidateDeltaControlBinding{Full: result.cut.Anchor, Owned: result.cut.Anchor, Retained: req.Base.Retained})
	access.MaxRoutes = req.Base.MaxRoutes
	if newService.routed != nil {
		// The compact routed checkpoint has current retained lookup only.
		// Keep the old session immutable for independently checked cleanup;
		// the new ready session needs only permanent owners/current data and
		// explicit unanswered Join candidates, not previous data/route maps.
		newService.base = compactRoutedRuntimeBindings(newService.base, &result.cut, &req.Admission.Admission.Approval.Join)
		for i := range len(access.PriorRoutes) - 1 {
			access.PriorRoutes[i].Retained = nil
		}
		access.MaxRoutes = len(req.Base.Retained)
	}
	return &ScaleDeviceRuntimeCompletion{CandidateIssuanceCompletion: result, Next: &ScaleStatusSession{service: &newService, access: access, budget: s.budget, identity: s.identity}}, nil
}
func (s *ScaleStatusSession) BeginDeviceAdmission(ctx context.Context, p *PreparedScaleDeviceAdmission, maxRetained int, expected uint64) (*ScaleDeviceRuntimeCompletion, error) {
	if p == nil || p.issuance == nil {
		return nil, artifact.ErrInvalid
	}
	access, delta, err := s.scaleOperation(ctx)
	if err != nil {
		return nil, err
	}
	plan, err := p.issuance.Plan()
	if err != nil {
		return nil, err
	}
	retained, err := nexttrust.DeriveCandidateScaleDevicePlanRoutes(ctx, delta, access.Prior, plan, maxRetained)
	if err != nil {
		return nil, err
	}
	req, err := candidateDerivedDeviceContext(access, &p.input, retained, s.service.publication.Roots.MaxRoots)
	if err != nil {
		return nil, err
	}
	result, err := s.service.BeginScaleDeviceAdmission(ctx, p.issuance, req, s.budget, expected)
	if err != nil {
		return nil, err
	}
	return s.completeDeviceRuntime(req, result)
}
func (s *ScaleStatusSession) ResumeDeviceAdmission(ctx context.Context, input *nexttrust.CandidateScaleDeviceAdmissionInput, maxRetained int, expected uint64) (*ScaleDeviceRuntimeCompletion, error) {
	access, delta, err := s.scaleOperation(ctx)
	if err != nil {
		return nil, err
	}
	pending, err := s.service.store.ReadIssuance(ctx)
	if err != nil {
		return nil, err
	}
	retained, err := nexttrust.DeriveCandidateScaleDevicePendingRoutes(ctx, delta, access.Prior, input, pending, maxRetained)
	if err != nil {
		return nil, err
	}
	req, err := candidateDerivedDeviceContext(access, input, retained, s.service.publication.Roots.MaxRoots)
	if err != nil {
		return nil, err
	}
	result, err := s.service.ResumeScaleDeviceAdmission(ctx, req, s.budget, expected)
	if err != nil {
		return nil, err
	}
	return s.completeDeviceRuntime(req, result)
}

func compactRoutedRuntimeBindings(bindings []nexttrust.CandidateOCIRootBinding, cut *nexttrust.CandidateFixtureCut, answered *nexttrust.CandidateFixtureLocator) []nexttrust.CandidateOCIRootBinding {
	return slices.DeleteFunc(bindings, func(binding nexttrust.CandidateOCIRootBinding) bool {
		loc := binding.Locator
		switch loc.Role {
		case nexttrust.CandidateFixtureSnapshotRoot:
			return loc != cut.Snapshot
		case nexttrust.CandidateFixtureCoverageRoot:
			return loc != cut.Coverage
		case nexttrust.CandidateFixtureJoinRequest:
			return loc == *answered
		case nexttrust.CandidateFixtureRootRecord, nexttrust.CandidateFixtureGrantRecord, nexttrust.CandidateFixtureAnchorControl, nexttrust.CandidateFixtureCommitRoot, nexttrust.CandidateFixtureCoverageCarry:
			return false
		}
		return false
	})
}
