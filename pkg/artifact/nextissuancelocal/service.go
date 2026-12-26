// Package nextissuancelocal orchestrates only isolated candidate bounded
// Cuts against an explicit loopback registry and dedicated local pin/outbox.
// It never uses the existing app, credentials, tag discovery or live GHCR.
package nextissuancelocal

import (
	"context"
	"errors"
	"slices"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/nextfixtureoci"
	"github.com/enbu-net/enbu/pkg/artifact/nextpinlocal"
	"github.com/enbu-net/enbu/pkg/artifact/nexttrust"
)

// The original v1 Store continues to implement these exact operations.
// The explicit signed adapter supplies a separate persistence mode; the
// shared orchestrator owns actual verification and transport ordering.
type candidateIssuanceStore interface {
	Read(ctx context.Context) (*nexttrust.CandidatePinState, error)
	ReadIssuance(ctx context.Context) (*nexttrust.CandidateIssuance, error)
	StageIssuance(ctx context.Context, plan *nexttrust.VerifiedCandidateIssuance, expected uint64) (*nexttrust.CandidateIssuance, error)
	CompleteIssuance(ctx context.Context, receipt *nexttrust.CandidatePinReceipt, expected uint64) (*nexttrust.CandidatePinState, error)
}

type Service struct {
	store               candidateIssuanceStore
	signed              bool
	routed              *routedMembershipStore
	publisher           *nextfixtureoci.LocalFixturePublisher
	host, control, data string
	base                []nexttrust.CandidateOCIRootBinding
	publication         nextfixtureoci.LocalFixturePublicationBudget
}

// New validates an explicit local network/address and six, seven or ten exact prior fixture
// bindings for the corresponding verified step. It performs no network write, no initialization of the pin and
// no creation of the caller-supplied dedicated state directory.
func New(store *nextpinlocal.Store, host, control, data string, base []nexttrust.CandidateOCIRootBinding, b nextfixtureoci.LocalFixturePublicationBudget) (*Service, error) {
	if store == nil || len(base) != 6 && len(base) != 7 && len(base) != 10 {
		return nil, artifact.ErrInvalid
	}
	return newService(store, host, control, data, base, b)
}

// NewMembership accepts a bounded explicit set of exact local bindings.
// The authority proof, not a sequence-specific root count, determines
// whether the supplied current checkpoint and intent roots suffice.
func NewMembership(store *nextpinlocal.Store, host, control, data string, base []nexttrust.CandidateOCIRootBinding, b nextfixtureoci.LocalFixturePublicationBudget) (*Service, error) {
	if store == nil || len(base) < 6 {
		return nil, artifact.ErrInvalid
	}
	return newService(store, host, control, data, base, b)
}
func newService(store candidateIssuanceStore, host, control, data string, base []nexttrust.CandidateOCIRootBinding, b nextfixtureoci.LocalFixturePublicationBudget) (*Service, error) {
	if store == nil || b.Roots.MaxRoots < len(base)+3 {
		return nil, artifact.ErrInvalid
	}
	pub, err := nextfixtureoci.NewLocalFixturePublisher(host, control, data)
	if err != nil {
		return nil, err
	}
	if _, err := nextfixtureoci.NewLocalReader(host, control, data, base, b.Roots); err != nil {
		return nil, err
	}
	return &Service{store: store, publisher: pub, host: host, control: control, data: data, base: slices.Clone(base), publication: b}, nil
}

// Begin stages exactly one already independently checked authored plan
// before any new remote mutation. A repeated Begin with the same completed
// exact plan and current generation only performs independent readback.
func (s *Service) Begin(ctx context.Context, plan *nexttrust.VerifiedCandidateIssuance, input *nexttrust.CandidateFirstCutInput, b nexttrust.CandidateFixtureBudget, expected uint64) (*nexttrust.CandidatePinState, error) {
	if input == nil {
		return nil, artifact.ErrInvalid
	}
	return stateOnly(s.begin(ctx, plan, firstStep(input, b), expected))
}

// Resume starts from persisted exact pending bytes; it does not need
// original plan memory or a signer. Caller identity remains in memory.
func (s *Service) Resume(ctx context.Context, input *nexttrust.CandidateFirstCutInput, b nexttrust.CandidateFixtureBudget, expected uint64) (*nexttrust.CandidatePinState, error) {
	if input == nil {
		return nil, artifact.ErrInvalid
	}
	return stateOnly(s.readAndResume(ctx, firstStep(input, b), expected))
}

// BeginSecond and ResumeSecond exercise the same exact outbox/receipt
// transition with the independently checked first Cut as predecessor.
// There is no separate seq-specific persistence or CAS implementation.
func (s *Service) BeginSecond(ctx context.Context, plan *nexttrust.VerifiedCandidateIssuance, input *nexttrust.CandidateSecondCutInput, b nexttrust.CandidateFixtureBudget, expected uint64) (*nexttrust.CandidatePinState, error) {
	if input == nil {
		return nil, artifact.ErrInvalid
	}
	return stateOnly(s.begin(ctx, plan, secondStep(input, b), expected))
}
func (s *Service) ResumeSecond(ctx context.Context, input *nexttrust.CandidateSecondCutInput, b nexttrust.CandidateFixtureBudget, expected uint64) (*nexttrust.CandidatePinState, error) {
	if input == nil {
		return nil, artifact.ErrInvalid
	}
	return stateOnly(s.readAndResume(ctx, secondStep(input, b), expected))
}

func (s *Service) begin(ctx context.Context, plan *nexttrust.VerifiedCandidateIssuance, step issuanceStep, expected uint64) (*CandidateIssuanceCompletion, error) {
	if s == nil || len(s.base) != step.baseRoots {
		return nil, artifact.ErrInvalid
	}
	if (s.signed && !step.scale) || (s.routed != nil && step.routed == nil) {
		return nil, nexttrust.ErrHandoverUnsupported
	}
	prior, _, err := plan.Positions()
	if err != nil {
		return nil, err
	}
	if prior.Sequence != step.prior || step.priorValue != nil && prior != *step.priorValue {
		return nil, nexttrust.ErrCandidatePinLink
	}
	pending, err := s.store.StageIssuance(ctx, plan, expected)
	if err == nil {
		return s.resume(ctx, pending, step, expected)
	}
	if !errors.Is(err, nexttrust.ErrCandidatePinLink) {
		return nil, err
	}
	// A successful commit followed by a lost response is distinguishable
	// only by exact prepared bytes and a fresh checked completed pin.
	raw, err := plan.Wire()
	if err != nil {
		return nil, err
	}
	pending, err = nexttrust.DecodeCandidateIssuance(raw, nexttrust.MaxCandidateIssuanceBytes)
	if err != nil {
		return nil, err
	}
	current, err := s.store.Read(ctx)
	if err != nil {
		return nil, err
	}
	_, next := pending.Positions()
	if current.LocalGeneration != expected {
		return nil, nexttrust.ErrCandidatePinGeneration
	}
	if current.Value != next {
		return nil, nexttrust.ErrCandidatePinLink
	}
	return s.resume(ctx, pending, step, expected)
}
func (s *Service) readAndResume(ctx context.Context, step issuanceStep, expected uint64) (*CandidateIssuanceCompletion, error) {
	if s == nil || len(s.base) != step.baseRoots {
		return nil, artifact.ErrInvalid
	}
	if (s.signed && !step.scale) || (s.routed != nil && step.routed == nil) {
		return nil, nexttrust.ErrHandoverUnsupported
	}
	pending, err := s.store.ReadIssuance(ctx)
	if err != nil {
		return nil, err
	}
	return s.resume(ctx, pending, step, expected)
}
func (s *Service) resume(ctx context.Context, pending *nexttrust.CandidateIssuance, step issuanceStep, expected uint64) (*CandidateIssuanceCompletion, error) {
	if (s.signed && !step.scale) || (s.routed != nil && step.routed == nil) {
		return nil, nexttrust.ErrHandoverUnsupported
	}
	current, err := s.store.Read(ctx)
	if err != nil {
		return nil, err
	}
	if current.LocalGeneration != expected {
		return nil, nexttrust.ErrCandidatePinGeneration
	}
	prior, next := pending.Positions()
	if prior.Sequence != step.prior || step.priorValue != nil && prior != *step.priorValue || current.Value != prior && current.Value != next {
		return nil, nexttrust.ErrCandidatePinLink
	}
	plan, err := s.reverify(ctx, pending, step)
	if err != nil {
		return nil, err
	}
	roots, locs, bindings, err := s.orderedRoots(plan)
	if err != nil {
		return nil, err
	}
	var outboxDigest nexttrust.CandidateLocalDigest
	if current.Value == prior {
		outboxDigest, err = s.checkRoutedBeforePublish(ctx, current, pending)
		if err != nil {
			return nil, err
		}
		// One bounded operation: material+Snapshot, then Coverage,
		// only then exact signed Anchor. No global tag/head assigned.
		got, err := s.publisher.Publish(ctx, roots, locs, &s.publication)
		if err != nil {
			return nil, err
		}
		if !slices.Equal(got.Bindings, bindings) {
			return nil, nexttrust.ErrReference
		}
	}
	// If pin already advanced, skip all writes. Fresh actual readback
	// still required before completion/cleanup or success is reported.
	all := append(slices.Clone(s.base), bindings...)
	reader, err := s.reader(all)
	if err != nil {
		return nil, err
	}
	state, receipt, err := s.completeActualReadback(ctx, current, pending, reader, &plan.Cut, step, expected, outboxDigest)
	if err != nil {
		return nil, err
	}
	return &CandidateIssuanceCompletion{Pin: state, Receipt: receipt, verifiedBindings: slices.Clone(all), cut: plan.Cut}, nil
}

func (s *Service) checkRoutedBeforePublish(ctx context.Context, current *nexttrust.CandidatePinState, pending *nexttrust.CandidateIssuance) (nexttrust.CandidateLocalDigest, error) {
	if s.routed == nil {
		return nexttrust.CandidateLocalDigest{}, nil
	}
	// Re-observe exact staged wrapper and local position after pending
	// verification, before provider publication. Carry this exact digest
	// through actual readback; Complete checks it again atomically.
	recovery, err := s.routed.store.ReadRecovery(ctx, s.routed.card)
	if err != nil {
		return nexttrust.CandidateLocalDigest{}, err
	}
	if !pending.SamePendingWire(recovery.Pending) {
		return nexttrust.CandidateLocalDigest{}, nexttrust.ErrCandidateIssuanceConflict
	}
	local, err := s.store.Read(ctx)
	if err != nil {
		return nexttrust.CandidateLocalDigest{}, err
	}
	if *local != *current {
		return nexttrust.CandidateLocalDigest{}, nexttrust.ErrCandidatePinGeneration
	}
	return recovery.Digest, nil
}

// The routed store must receive its exact combined publication and
// prepared checkpoint before it may advance the durable pin. Existing
// v1/signed and already-next cleanup use the unchanged plain readback.
func (s *Service) completeActualReadback(ctx context.Context, current *nexttrust.CandidatePinState, pending *nexttrust.CandidateIssuance, reader *nexttrust.CandidateFixtureOCIReader, cut *nexttrust.CandidateFixtureCut, step issuanceStep, expected uint64, digest nexttrust.CandidateLocalDigest) (*nexttrust.CandidatePinState, *nexttrust.CandidatePinReceipt, error) {
	prior, _ := pending.Positions()
	if s.routed != nil && current.Value == prior {
		if digest == (nexttrust.CandidateLocalDigest{}) {
			return nil, nil, artifact.ErrInvalid
		}
		req := &nexttrust.CandidateRoutedCheckpointPreparation{Current: current, Expected: expected, OutboxDigest: digest, AcquireSigner: s.routed.signer}
		verified, err := step.routed(ctx, reader, cut, req)
		if err != nil {
			return nil, nil, err
		}
		if verified == nil || verified.Receipt == nil || verified.Checkpoint == nil {
			return nil, nil, artifact.ErrInvalid
		}
		state, err := s.routed.completeChecked(ctx, verified.Receipt, verified.Checkpoint, expected)
		if err != nil {
			return nil, nil, err
		}
		return state, verified.Receipt, nil
	}
	receipt, err := step.pin(ctx, reader, cut)
	if err != nil {
		return nil, nil, err
	}
	state, err := s.store.CompleteIssuance(ctx, receipt, expected)
	if err != nil {
		return nil, nil, err
	}
	return state, receipt, nil
}
func (s *Service) reader(bindings []nexttrust.CandidateOCIRootBinding) (*nexttrust.CandidateFixtureOCIReader, error) {
	return nextfixtureoci.NewLocalReader(s.host, s.control, s.data, bindings, s.publication.Roots)
}
func (s *Service) reverify(ctx context.Context, pending *nexttrust.CandidateIssuance, step issuanceStep) (*nexttrust.CandidateCutPlan, error) {
	reader, err := s.reader(s.base)
	if err != nil {
		return nil, err
	}
	verified, err := step.reverify(ctx, reader, pending)
	if err != nil {
		return nil, err
	}
	return verified.Plan()
}
func (s *Service) orderedRoots(plan *nexttrust.CandidateCutPlan) ([]nexttrust.CandidateFixtureBundle, []nexttrust.CandidateFixtureLocator, []nexttrust.CandidateOCIRootBinding, error) {
	if plan == nil || len(plan.Bundles) != 3 {
		return nil, nil, nil, artifact.ErrInvalid
	}
	roots := []nexttrust.CandidateFixtureBundle{plan.Bundles[1], plan.Bundles[2], plan.Bundles[0]}
	locs := []nexttrust.CandidateFixtureLocator{plan.Cut.Snapshot, plan.Cut.Coverage, plan.Cut.Anchor}
	bindings := make([]nexttrust.CandidateOCIRootBinding, 0, 3)
	for i := range roots {
		root, err := nexttrust.EncodeCandidateOCIFixtureRoot(&roots[i], &locs[i], s.publication.Roots)
		if err != nil {
			return nil, nil, nil, err
		}
		bindings = append(bindings, root.Binding)
	}
	// Check complete binding set before any publication (no duplicate
	// root locator, bounded exact placement and canonical bindings).
	if _, err := s.reader(append(slices.Clone(s.base), bindings...)); err != nil {
		return nil, nil, nil, err
	}
	return roots, locs, bindings, nil
}

// CandidateIssuanceCompletion includes the live actual readback receipt
// only after the exact local transition and cleanup are complete.
type CandidateIssuanceCompletion struct {
	Pin              *nexttrust.CandidatePinState
	Receipt          *nexttrust.CandidatePinReceipt
	verifiedBindings []nexttrust.CandidateOCIRootBinding
	cut              nexttrust.CandidateFixtureCut
}

func stateOnly(out *CandidateIssuanceCompletion, err error) (*nexttrust.CandidatePinState, error) {
	if err != nil {
		return nil, err
	}
	return out.Pin, nil
}
