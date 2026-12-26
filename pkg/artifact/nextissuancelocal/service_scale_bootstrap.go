package nextissuancelocal

import (
	"context"
	"errors"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/nextpinlocal"
	"github.com/enbu-net/enbu/pkg/artifact/nexttrust"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
)

// ScaleBootstrapStep is an internal supplied historical witness, not an
// authorization or a new operation. Exactly one original intent is needed.
// There is no persisted plaintext recipe or normative discovery format.
type ScaleBootstrapStep struct {
	Cut             nexttrust.CandidateFixtureCut
	Admission       *nexttrust.CandidateScaleAdmissionInput
	DeviceAdmission *nexttrust.CandidateScaleDeviceAdmissionInput
}
type ScaleBootstrapWitness struct {
	Initial  nexttrust.CandidateFixtureInput
	Coverage nexttrust.CandidateFixtureLocator
	Steps    []ScaleBootstrapStep
	// Already known Join locations are independently re-observed, never
	// verified admissions or automatically approved by bootstrap.
	KnownJoins             []nexttrust.CandidateFixtureLocator
	MaxRoutes, MaxRetained int
}

type scaleBootstrapLocal struct {
	Local   *nexttrust.CandidatePinState
	Target  nexttrust.CandidatePinValue
	Pending *nexttrust.CandidateIssuance
}

// ReconstructScaleStatusSession independently verifies a bounded exact
// prior history against actual immutable local OCI roots and the local
// pinned position. It accepts no opaque prior receipt or retained map,
// performs no network publication or local pin/outbox mutation, and never
// discovers missing roots. The recipe is a transient witness input only.
func (s *Service) ReconstructScaleStatusSession(ctx context.Context, w *ScaleBootstrapWitness, b nexttrust.CandidateFixtureBudget, identity CandidateScaleIdentityProvider) (*ScaleStatusSession, error) {
	if s == nil || s.store == nil || w == nil || identity == nil || w.Initial.Identity != nil || len(w.Steps) > nexttrust.CandidateBoundedHistoryLimit || w.MaxRoutes < 0 || w.MaxRoutes > 1<<20 || w.MaxRetained < 0 || w.MaxRetained > 8192 {
		return nil, artifact.ErrInvalid
	}
	local, err := s.scaleBootstrapReadLocal(ctx)
	if err != nil {
		return nil, err
	}
	if local.Pending != nil && len(w.KnownJoins) == 0 {
		return nil, nexttrust.ErrReference
	}
	if uint64(len(w.Steps)) != local.Target.Sequence {
		return nil, nexttrust.ErrCandidatePinLink
	}
	if err = validateBootstrapBindings(s.base, w); err != nil {
		return nil, err
	}
	initial := w.Initial
	initial.Identity, err = identity(ctx)
	if err != nil {
		return nil, err
	}
	if initial.Identity == nil {
		return nil, artifact.ErrAuthority
	}
	prior, routes, err := s.replayScaleBootstrap(ctx, w, &initial, b)
	if err != nil {
		return nil, err
	}
	value, err := prior.Value()
	if err != nil {
		return nil, err
	}
	if value != local.Target {
		return nil, nexttrust.ErrCandidatePinLink
	}
	initial.Identity = nil
	access := &ScaleWorkspaceAccess{Initial: &initial, Prior: prior, PriorRoutes: routes, MaxRoutes: w.MaxRoutes}
	session, err := NewScaleStatusSession(s, access, b, identity)
	if err != nil {
		return nil, err
	}
	// Independently re-open the final actual authority and verify local
	// pending/ready phase before returning even the reconstructed session.
	recovery, err := session.ApprovalRecovery(ctx)
	if err != nil {
		return nil, err
	}
	if recovery.LocalGeneration != local.Local.LocalGeneration || (recovery.Phase == ScaleApprovalReady) != (local.Pending == nil) {
		return nil, nexttrust.ErrCandidateIssuanceConflict
	}
	if err = verifyBootstrapKnownJoins(ctx, session, w.KnownJoins, local.Pending != nil); err != nil {
		return nil, err
	}
	after, err := s.scaleBootstrapReadLocal(ctx)
	if err != nil {
		return nil, err
	}
	if !local.same(after) {
		return nil, nexttrust.ErrCandidateIssuanceConflict
	}
	return session, nil
}
func (s *Service) scaleBootstrapReadLocal(ctx context.Context) (*scaleBootstrapLocal, error) {
	local, err := s.store.Read(ctx)
	if err != nil {
		return nil, err
	}
	out := &scaleBootstrapLocal{Local: local, Target: local.Value}
	pending, err := s.store.ReadIssuance(ctx)
	if errors.Is(err, nextpinlocal.ErrNoCandidateIssuance) {
		return out, nil
	}
	if err != nil {
		return nil, err
	}
	prior, next := pending.Positions()
	if local.Value != prior && local.Value != next {
		return nil, nexttrust.ErrCandidatePinLink
	}
	out.Target = prior
	out.Pending = pending
	return out, nil
}
func (a *scaleBootstrapLocal) same(other *scaleBootstrapLocal) bool {
	return a != nil && other != nil && a.Local != nil && other.Local != nil && *a.Local == *other.Local && a.Target == other.Target && ((a.Pending == nil && other.Pending == nil) || a.Pending.SamePendingWire(other.Pending))
}

func (s *Service) replayScaleBootstrap(ctx context.Context, w *ScaleBootstrapWitness, initial *nexttrust.CandidateFixtureInput, b nexttrust.CandidateFixtureBudget) (*nexttrust.CandidateScaleAuthorityReceipt, []nexttrust.CandidateDeltaControlBinding, error) {
	source, err := s.reader(s.base)
	if err != nil {
		return nil, nil, err
	}
	prior, err := nexttrust.VerifyCandidateScaleGenesisAuthority(ctx, source, initial, &w.Coverage, b)
	if err != nil {
		return nil, nil, err
	}
	routes := []nexttrust.CandidateDeltaControlBinding{{Full: initial.Anchor, Owned: initial.Anchor}}
	for i := range w.Steps {
		step := &w.Steps[i]
		oldDelta, e := nexttrust.NewCandidateDeltaFixtureReader(source, routes, w.MaxRoutes)
		if e != nil {
			return nil, nil, e
		}
		retained, e := nexttrust.DeriveCandidateScalePublishedRoutes(ctx, oldDelta, prior, &step.Cut, w.MaxRetained)
		if e != nil {
			return nil, nil, e
		}
		if e = nexttrust.CheckCandidateScaleRouteBudget(routes, retained, w.MaxRoutes, s.publication.Roots.MaxRoots); e != nil {
			return nil, nil, e
		}
		routes = append(routes, nexttrust.CandidateDeltaControlBinding{Full: step.Cut.Anchor, Owned: step.Cut.Anchor, Retained: retained})
		current, e := nexttrust.NewCandidateDeltaFixtureReader(source, routes, w.MaxRoutes)
		if e != nil {
			return nil, nil, e
		}
		prior, e = verifyScaleBootstrapStep(ctx, current, initial, prior, step, b)
		if e != nil {
			return nil, nil, e
		}
	}
	return prior, routes, nil
}
func verifyScaleBootstrapStep(ctx context.Context, current *nexttrust.CandidateDeltaFixtureReader, initial *nexttrust.CandidateFixtureInput, prior *nexttrust.CandidateScaleAuthorityReceipt, step *ScaleBootstrapStep, b nexttrust.CandidateFixtureBudget) (*nexttrust.CandidateScaleAuthorityReceipt, error) {
	if step.Admission != nil && step.DeviceAdmission == nil {
		_, next, err := nexttrust.VerifyCandidatePublishedScaleAdmission(ctx, current, initial, prior, step.Admission, &step.Cut, b)
		return next, err
	}
	if step.Admission == nil && step.DeviceAdmission != nil {
		_, next, err := nexttrust.VerifyCandidatePublishedScaleDeviceAdmission(ctx, current, initial, prior, step.DeviceAdmission, &step.Cut, b)
		return next, err
	}
	return nil, artifact.ErrInvalid
}

// A bootstrap cannot silently keep arbitrary mixed roots as trusted
// runtime context. Exact used roots and separately declared known Join
// roots must account for every binding; the latter are not admissions.
func validateBootstrapBindings(base []nexttrust.CandidateOCIRootBinding, w *ScaleBootstrapWitness) error {
	if len(w.KnownJoins) > len(base) {
		return nextwire.ErrPayloadBudget
	}
	want := map[nexttrust.CandidateFixtureLocator]bool{w.Initial.Root: true, w.Initial.Grant: true, w.Initial.Anchor: true, w.Initial.Snapshot: true, w.Coverage: true}
	for i := range w.Steps {
		step := &w.Steps[i]
		intent, err := bootstrapStepIntent(step)
		if err != nil {
			return err
		}
		want[step.Cut.Anchor] = true
		want[step.Cut.Snapshot] = true
		want[step.Cut.Coverage] = true
		want[intent.Approval.Join] = true
		if len(intent.Commits) > 1 {
			return artifact.ErrInvalid
		}
		for i := range intent.Commits {
			want[intent.Commits[i]] = true
		}
	}
	for i := range w.KnownJoins {
		loc := &w.KnownJoins[i]
		if loc.Role != nexttrust.CandidateFixtureJoinRequest || want[*loc] {
			return nexttrust.ErrReference
		}
		want[*loc] = true
	}
	if len(want) != len(base) {
		return nexttrust.ErrReference
	}
	for i := range base {
		if !want[base[i].Locator] {
			return nexttrust.ErrReference
		}
		delete(want, base[i].Locator)
	}
	return nil
}
func bootstrapStepIntent(step *ScaleBootstrapStep) (*nexttrust.CandidateScaleAdmissionInput, error) {
	if step.Admission != nil && step.DeviceAdmission == nil {
		return step.Admission, nil
	}
	if step.Admission == nil && step.DeviceAdmission != nil {
		return &step.DeviceAdmission.Admission, nil
	}
	return nil, artifact.ErrInvalid
}

func verifyBootstrapKnownJoins(ctx context.Context, session *ScaleStatusSession, joins []nexttrust.CandidateFixtureLocator, pending bool) error {
	review := session.ReviewJoin
	if pending {
		review = session.ReviewPendingJoin
	}
	for i := range joins {
		if _, err := review(ctx, &joins[i]); err != nil {
			return err
		}
	}
	return nil
}
