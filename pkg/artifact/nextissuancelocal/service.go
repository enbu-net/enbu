// Package nextissuancelocal orchestrates only the isolated candidate first
// Cut against an explicit loopback registry and dedicated local pin/outbox.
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

// New validates an explicit local network/address and exact prior fixture
// bindings. It performs no network write, no initialization of the pin and
// no creation of the caller-supplied dedicated state directory.
func New(store *nextpinlocal.Store, host, control, data string, base []nexttrust.CandidateOCIRootBinding, b nextfixtureoci.LocalFixturePublicationBudget) (*Service, error) {
	if store == nil || len(base) != 6 || b.Roots.MaxRoots < 9 {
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
	if s == nil || input == nil {
		return nil, artifact.ErrInvalid
	}
	pending, err := s.store.StageIssuance(ctx, plan, expected)
	if err == nil {
		return s.resume(ctx, pending, input, b, expected)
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
	return s.resume(ctx, pending, input, b, expected)
}

// Resume starts from persisted exact pending bytes; it does not require
// original plan memory or a signer. Identity/keys come from the caller's
// actual in-memory input and are never persisted by this service.
func (s *Service) Resume(ctx context.Context, input *nexttrust.CandidateFirstCutInput, b nexttrust.CandidateFixtureBudget, expected uint64) (*nexttrust.CandidatePinState, error) {
	if s == nil || input == nil {
		return nil, artifact.ErrInvalid
	}
	pending, err := s.store.ReadIssuance(ctx)
	if err != nil {
		return nil, err
	}
	return s.resume(ctx, pending, input, b, expected)
}

func (s *Service) resume(ctx context.Context, pending *nexttrust.CandidateIssuance, input *nexttrust.CandidateFirstCutInput, b nexttrust.CandidateFixtureBudget, expected uint64) (*nexttrust.CandidatePinState, error) {
	current, err := s.store.Read(ctx)
	if err != nil {
		return nil, err
	}
	if current.LocalGeneration != expected {
		return nil, nexttrust.ErrCandidatePinGeneration
	}
	prior, next := pending.Positions()
	if current.Value != prior && current.Value != next {
		return nil, nexttrust.ErrCandidatePinLink
	}
	plan, err := s.reverify(ctx, pending, input, b)
	if err != nil {
		return nil, err
	}
	roots, locs, bindings, err := s.orderedRoots(plan)
	if err != nil {
		return nil, err
	}
	if current.Value == prior {
		// One bounded operation: all material+Snapshot, then Coverage,
		// only then the durable signed Anchor root. Each exact immutable
		// retry is safe; no global tag/head is assigned.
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
	receipt, err := nexttrust.VerifyCandidateFirstCutPin(ctx, reader, input, &plan.Cut, b)
	if err != nil {
		return nil, err
	}
	return s.store.CompleteIssuance(ctx, receipt, expected)
}
func (s *Service) reader(bindings []nexttrust.CandidateOCIRootBinding) (*nexttrust.CandidateFixtureOCIReader, error) {
	return nextfixtureoci.NewLocalReader(s.host, s.control, s.data, bindings, s.publication.Roots)
}
func (s *Service) reverify(ctx context.Context, pending *nexttrust.CandidateIssuance, input *nexttrust.CandidateFirstCutInput, b nexttrust.CandidateFixtureBudget) (*nexttrust.CandidateFirstCutPlan, error) {
	reader, err := s.reader(s.base)
	if err != nil {
		return nil, err
	}
	prior, err := nexttrust.VerifyCandidateGenesisPin(ctx, reader, &input.Initial, &input.InitialCoverage, b)
	if err != nil {
		return nil, err
	}
	verified, err := nexttrust.VerifyRecoveredCandidateIssuanceOCI(ctx, reader, input, pending, prior, b)
	if err != nil {
		return nil, err
	}
	return verified.Plan()
}
func (s *Service) orderedRoots(plan *nexttrust.CandidateFirstCutPlan) ([]nexttrust.CandidateFixtureBundle, []nexttrust.CandidateFixtureLocator, []nexttrust.CandidateOCIRootBinding, error) {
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
