// Package nextissuancelocal orchestrates only the isolated candidate first and second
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

type Service struct {
	store               *nextpinlocal.Store
	publisher           *nextfixtureoci.LocalFixturePublisher
	host, control, data string
	base                []nexttrust.CandidateOCIRootBinding
	publication         nextfixtureoci.LocalFixturePublicationBudget
}

// New validates an explicit local network/address and six or ten exact prior fixture
// bindings for the corresponding verified step. It performs no network write, no initialization of the pin and
// no creation of the caller-supplied dedicated state directory.
func New(store *nextpinlocal.Store, host, control, data string, base []nexttrust.CandidateOCIRootBinding, b nextfixtureoci.LocalFixturePublicationBudget) (*Service, error) {
	if store == nil || (len(base) != 6 && len(base) != 10) || b.Roots.MaxRoots < len(base)+3 {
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

type issuanceStep struct {
	prior     uint64
	baseRoots int
	reverify  func(context.Context, *nexttrust.CandidateFixtureOCIReader, *nexttrust.CandidateIssuance) (*nexttrust.VerifiedCandidateIssuance, error)
	pin       func(context.Context, *nexttrust.CandidateFixtureOCIReader, *nexttrust.CandidateFixtureCut) (*nexttrust.CandidatePinReceipt, error)
}

// Begin stages exactly one already independently checked authored plan
// before any new remote mutation. A repeated Begin with the same completed
// exact plan and current generation only performs independent readback.
func (s *Service) Begin(ctx context.Context, plan *nexttrust.VerifiedCandidateIssuance, input *nexttrust.CandidateFirstCutInput, b nexttrust.CandidateFixtureBudget, expected uint64) (*nexttrust.CandidatePinState, error) {
	if input == nil {
		return nil, artifact.ErrInvalid
	}
	return s.begin(ctx, plan, firstStep(input, b), expected)
}

// Resume starts from persisted exact pending bytes; it does not need
// original plan memory or a signer. Caller identity remains in memory.
func (s *Service) Resume(ctx context.Context, input *nexttrust.CandidateFirstCutInput, b nexttrust.CandidateFixtureBudget, expected uint64) (*nexttrust.CandidatePinState, error) {
	if input == nil {
		return nil, artifact.ErrInvalid
	}
	return s.readAndResume(ctx, firstStep(input, b), expected)
}

// BeginSecond and ResumeSecond exercise the same exact outbox/receipt
// transition with the independently checked first Cut as predecessor.
// There is no separate seq-specific persistence or CAS implementation.
func (s *Service) BeginSecond(ctx context.Context, plan *nexttrust.VerifiedCandidateIssuance, input *nexttrust.CandidateSecondCutInput, b nexttrust.CandidateFixtureBudget, expected uint64) (*nexttrust.CandidatePinState, error) {
	if input == nil {
		return nil, artifact.ErrInvalid
	}
	return s.begin(ctx, plan, secondStep(input, b), expected)
}
func (s *Service) ResumeSecond(ctx context.Context, input *nexttrust.CandidateSecondCutInput, b nexttrust.CandidateFixtureBudget, expected uint64) (*nexttrust.CandidatePinState, error) {
	if input == nil {
		return nil, artifact.ErrInvalid
	}
	return s.readAndResume(ctx, secondStep(input, b), expected)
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
func (s *Service) begin(ctx context.Context, plan *nexttrust.VerifiedCandidateIssuance, step issuanceStep, expected uint64) (*nexttrust.CandidatePinState, error) {
	if s == nil || len(s.base) != step.baseRoots {
		return nil, artifact.ErrInvalid
	}
	prior, _, err := plan.Positions()
	if err != nil {
		return nil, err
	}
	if prior.Sequence != step.prior {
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
func (s *Service) readAndResume(ctx context.Context, step issuanceStep, expected uint64) (*nexttrust.CandidatePinState, error) {
	if s == nil || len(s.base) != step.baseRoots {
		return nil, artifact.ErrInvalid
	}
	pending, err := s.store.ReadIssuance(ctx)
	if err != nil {
		return nil, err
	}
	return s.resume(ctx, pending, step, expected)
}
func (s *Service) resume(ctx context.Context, pending *nexttrust.CandidateIssuance, step issuanceStep, expected uint64) (*nexttrust.CandidatePinState, error) {
	current, err := s.store.Read(ctx)
	if err != nil {
		return nil, err
	}
	if current.LocalGeneration != expected {
		return nil, nexttrust.ErrCandidatePinGeneration
	}
	prior, next := pending.Positions()
	if prior.Sequence != step.prior || current.Value != prior && current.Value != next {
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
	if current.Value == prior {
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
	receipt, err := step.pin(ctx, reader, &plan.Cut)
	if err != nil {
		return nil, err
	}
	return s.store.CompleteIssuance(ctx, receipt, expected)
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
