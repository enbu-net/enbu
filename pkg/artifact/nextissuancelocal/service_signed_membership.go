package nextissuancelocal

import (
	"context"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/nextfixtureoci"
	"github.com/enbu-net/enbu/pkg/artifact/nextpinlocal"
	"github.com/enbu-net/enbu/pkg/artifact/nexttrust"
	"github.com/enbu-net/enbu/pkg/signing"
)

// CandidateSignedMembershipSigner returns an operation-owned signer.
// It is acquired only after independently verified actual publication,
// when the exact signed local checkpoint truly needs advancement.
type CandidateSignedMembershipSigner func(context.Context) (signing.Signer, error)

type signedMembershipStore struct {
	store    *nextpinlocal.SignedCheckpointStore
	card     []byte
	identity nexttrust.CandidatePinValue
	signer   CandidateSignedMembershipSigner
}

// NewSignedMembership explicitly selects the isolated signed candidate
// scale admission mode. Existing New/NewMembership and the production
// app still use their existing paths. It independently fetches actual
// exact initial signed records/card, not a caller supplied raw signer
// card, and checks the already initialized local signed pin identity.
// No discovery, publication or current authority advancement here.
func NewSignedMembership(ctx context.Context, store *nextpinlocal.SignedCheckpointStore, host, control, data string, base []nexttrust.CandidateOCIRootBinding, publication nextfixtureoci.LocalFixturePublicationBudget, initial *nexttrust.CandidateFixtureInput, b nexttrust.CandidateFixtureBudget, signer CandidateSignedMembershipSigner) (*Service, error) {
	if store == nil || initial == nil || signer == nil || len(base) < 6 {
		return nil, artifact.ErrInvalid
	}
	if initial.PathMode != nexttrust.CandidateFixtureDirectPath {
		return nil, nexttrust.ErrHandoverUnsupported
	}
	adapter := &signedMembershipStore{store: store, signer: signer}
	service, err := newService(adapter, host, control, data, base, publication)
	if err != nil {
		return nil, err
	}
	reader, err := service.reader(service.base)
	if err != nil {
		return nil, err
	}
	public, err := nexttrust.ReadCandidateInitialAuthorityPublic(ctx, reader, initial, b)
	if err != nil {
		return nil, err
	}
	adapter.card, adapter.identity = public.Card, public.Pin
	if _, err = adapter.Read(ctx); err != nil {
		return nil, err
	}
	service.signed = true
	return service, nil
}
func (s *signedMembershipStore) Read(ctx context.Context) (*nexttrust.CandidatePinState, error) {
	local, err := s.store.Read(ctx, s.card, nil)
	if err != nil {
		return nil, err
	}
	state, err := local.State()
	if err != nil {
		return nil, err
	}
	if !s.matchesIdentity(&state.Value) {
		return nil, nexttrust.ErrCandidatePinIdentity
	}
	return &state, nil
}
func (s *signedMembershipStore) matchesIdentity(v *nexttrust.CandidatePinValue) bool {
	id := &s.identity
	return v.Workspace == id.Workspace && v.Scope == id.Scope && v.Device == id.Device && v.Root == id.Root && v.Grant == id.Grant && v.Term == id.Term
}
func (s *signedMembershipStore) ReadIssuance(ctx context.Context) (*nexttrust.CandidateIssuance, error) {
	return s.store.ReadIssuance(ctx)
}
func (s *signedMembershipStore) StageIssuance(ctx context.Context, p *nexttrust.VerifiedCandidateIssuance, expected uint64) (*nexttrust.CandidateIssuance, error) {
	prior, _, err := p.Positions()
	if err != nil {
		return nil, err
	}
	if !s.matchesIdentity(&prior) {
		return nil, nexttrust.ErrCandidatePinIdentity
	}
	return s.store.StageIssuance(ctx, p, s.card, expected)
}
func (s *signedMembershipStore) CompleteIssuance(ctx context.Context, receipt *nexttrust.CandidatePinReceipt, expected uint64) (*nexttrust.CandidatePinState, error) {
	current, err := s.Read(ctx)
	if err != nil {
		return nil, err
	}
	next, changed, err := nexttrust.ApplyCandidatePin(current, receipt, expected)
	if err != nil {
		return nil, err
	}
	var prepared *nexttrust.CandidateSignedLocalCheckpoint
	if changed {
		prepared, err = s.prepareSignedAdvance(ctx, next, receipt)
		if err != nil {
			return nil, err
		}
	}
	got, err := s.store.CompleteIssuance(ctx, receipt, prepared, s.card, expected)
	if err != nil {
		return nil, err
	}
	state, err := got.State()
	if err != nil {
		return nil, err
	}
	return &state, nil
}
func (s *signedMembershipStore) prepareSignedAdvance(ctx context.Context, next *nexttrust.CandidatePinState, receipt *nexttrust.CandidatePinReceipt) (*nexttrust.CandidateSignedLocalCheckpoint, error) {
	authority, err := receipt.ScaleAuthority()
	if err != nil {
		return nil, err
	}
	pending, err := s.store.ReadIssuance(ctx)
	if err != nil {
		return nil, err
	}
	if !nexttrust.MatchesCandidateIssuance(pending, receipt) {
		return nil, nexttrust.ErrCandidateIssuanceConflict
	}
	signer, err := s.signer(ctx)
	if err != nil {
		return nil, err
	}
	if signer == nil {
		return nil, artifact.ErrAuthority
	}
	defer func() { _ = signer.Close() }()
	return nexttrust.PrepareCandidateSignedLocalCheckpoint(next, receipt, authority, s.card, signer)
}
