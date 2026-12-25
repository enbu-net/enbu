package nextissuancelocal

import (
	"context"
	"maps"
	"slices"

	agefile "filippo.io/age"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/nexttrust"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
)

// ScaleWorkspaceAccess is assembled only by the experimental application
// runtime from its local state and exact verified transport context. It is
// not an RPC DTO or user-supplied route map. Proof remains in memory and
// must be reconstructed from actual signed roots after process loss.
type ScaleWorkspaceAccess struct {
	Initial     *nexttrust.CandidateFixtureInput
	Prior       *nexttrust.CandidateScaleAuthorityReceipt
	PriorRoutes []nexttrust.CandidateDeltaControlBinding
	MaxRoutes   int
}
type ScaleWorkspaceStatus struct {
	LocalGeneration uint64
	Verified        nexttrust.CandidateScaleStatus
}

// ReadScaleWorkspaceStatus never publishes, discovers tags or advances a
// pin. It verifies actual pinned Snapshot/history against a live opaque
// authority proof and checks the local generation again before returning.
func (s *Service) ReadScaleWorkspaceStatus(ctx context.Context, in *ScaleWorkspaceAccess, b nexttrust.CandidateFixtureBudget) (*ScaleWorkspaceStatus, error) {
	if s == nil || in == nil || in.Initial == nil || in.Prior == nil {
		return nil, artifact.ErrInvalid
	}
	if err := nexttrust.CheckCandidateScaleRouteBudget(in.PriorRoutes, nil, in.MaxRoutes, s.publication.Roots.MaxRoots); err != nil {
		return nil, err
	}
	proof, err := in.Prior.Value()
	if err != nil {
		return nil, err
	}
	local, err := s.store.Read(ctx)
	if err != nil {
		return nil, err
	}
	if local.Value != proof {
		return nil, nexttrust.ErrCandidatePinLink
	}
	routes := slices.Clone(in.PriorRoutes)
	for i := range routes {
		routes[i].Retained = maps.Clone(routes[i].Retained)
	}
	source, err := s.reader(s.base)
	if err != nil {
		return nil, err
	}
	delta, err := nexttrust.NewCandidateDeltaFixtureReader(source, routes, in.MaxRoutes)
	if err != nil {
		return nil, err
	}
	status, err := nexttrust.ReadCandidateScaleAuthorityStatus(ctx, delta, in.Initial, in.Prior, b)
	if err != nil {
		return nil, err
	}
	exact, err := s.store.Read(ctx)
	if err != nil {
		return nil, err
	}
	if *exact != *local || status.Pin != exact.Value {
		return nil, nexttrust.ErrCandidatePinGeneration
	}
	return &ScaleWorkspaceStatus{LocalGeneration: exact.LocalGeneration, Verified: *status}, nil
}

// ScaleStatusSession is an explicitly constructed experimental runtime
// port. No UI caller supplies fixture locators or raw proof. Its access
// snapshot is immutable; construct a new port only after independently
// verified pin advancement or prior reconstruction.
type CandidateScaleIdentityProvider func(context.Context) (*agefile.HybridIdentity, error)
type ScaleStatusSession struct {
	service  *Service
	access   ScaleWorkspaceAccess
	budget   nexttrust.CandidateFixtureBudget
	identity CandidateScaleIdentityProvider
}

func NewScaleStatusSession(s *Service, in *ScaleWorkspaceAccess, b nexttrust.CandidateFixtureBudget, identity CandidateScaleIdentityProvider) (*ScaleStatusSession, error) {
	if s == nil || in == nil || in.Initial == nil || in.Prior == nil || identity == nil {
		return nil, artifact.ErrInvalid
	}
	if err := nexttrust.CheckCandidateScaleRouteBudget(in.PriorRoutes, nil, in.MaxRoutes, s.publication.Roots.MaxRoots); err != nil {
		return nil, err
	}
	if _, err := in.Prior.Value(); err != nil {
		return nil, err
	}
	access := *in
	initial := *in.Initial
	initial.Identity = nil
	initial.Commits = slices.Clone(initial.Commits)
	initial.MaterialReads = slices.Clone(initial.MaterialReads)
	if initial.Cut != nil {
		cut := *initial.Cut
		initial.Cut = &cut
	}
	access.Initial = &initial
	access.PriorRoutes = slices.Clone(in.PriorRoutes)
	for i := range access.PriorRoutes {
		access.PriorRoutes[i].Retained = maps.Clone(access.PriorRoutes[i].Retained)
	}
	return &ScaleStatusSession{service: s, access: access, budget: b, identity: identity}, nil
}
func (s *ScaleStatusSession) runtimeAccess(ctx context.Context) (*ScaleWorkspaceAccess, error) {
	if s == nil || s.service == nil || s.identity == nil || s.access.Initial == nil {
		return nil, artifact.ErrInvalid
	}
	identity, err := s.identity(ctx)
	if err != nil {
		return nil, err
	}
	if identity == nil {
		return nil, artifact.ErrInvalid
	}
	init := *s.access.Initial
	init.Identity = identity
	access := s.access
	access.Initial = &init
	return &access, nil
}
func (s *ScaleStatusSession) Status(ctx context.Context) (*ScaleWorkspaceStatus, error) {
	access, err := s.runtimeAccess(ctx)
	if err != nil {
		return nil, err
	}
	return s.service.ReadScaleWorkspaceStatus(ctx, access, s.budget)
}

// PinnedCheckpoint reads an independently re-opened exact accepted current
// checkpoint through a separate read-only witness. Old data may be GC'd;
// no caller can turn this observation into a publication receipt.
func (s *ScaleStatusSession) PinnedCheckpoint(ctx context.Context, selected *nextwire.VersionID) (*nexttrust.CandidatePinnedCheckpointObservation, error) {
	access, delta, err := s.scaleOperation(ctx)
	if err != nil {
		return nil, err
	}
	local, err := s.requireCurrentPin(access, ctx)
	if err != nil {
		return nil, err
	}
	w, err := nexttrust.NewCandidatePinnedCheckpointWitness(access.Prior)
	if err != nil {
		return nil, err
	}
	in := &nexttrust.CandidatePinnedCheckpointAccess{Genesis: access.Initial.Genesis, Root: access.Initial.Root, Grant: access.Initial.Grant, Device: access.Initial.Device, Identity: access.Initial.Identity}
	out, err := nexttrust.ReadCandidatePinnedCheckpoint(ctx, delta, in, &local.Value, w, selected, s.budget)
	if err != nil {
		return nil, err
	}
	exact, err := s.requireCurrentPin(access, ctx)
	if err != nil {
		return nil, err
	}
	if *exact != *local {
		return nil, nexttrust.ErrCandidatePinGeneration
	}
	return out, nil
}
