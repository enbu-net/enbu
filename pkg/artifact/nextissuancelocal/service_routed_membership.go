package nextissuancelocal

import (
	"bytes"
	"context"
	"errors"
	"slices"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/nextfixtureoci"
	"github.com/enbu-net/enbu/pkg/artifact/nextpinlocal"
	"github.com/enbu-net/enbu/pkg/artifact/nexttrust"
)

type routedMembershipStore struct {
	store    *nextpinlocal.EncryptedAuthorityCheckpointStore
	card     []byte
	identity nexttrust.CandidatePinValue
	signer   CandidateSignedMembershipSigner
}

// RoutedMembershipAccess is an internal explicit candidate request, not
// UI input. Local expected pin and independently known own device/card
// remain the trust root; Join roots are merely explicit review candidates.
type RoutedMembershipAccess struct {
	Expected   *nexttrust.CandidatePinState
	Access     nexttrust.CandidatePinnedCheckpointAccess
	Card       []byte
	KnownJoins []nexttrust.CandidateOCIRootBinding
}

// NewRoutedMembership constructs the existing candidate service/session
// from the independently restored encrypted authority checkpoint, without
// a historical recipe or caller-supplied retained map. It never publishes,
// changes local state, discovers roots or uses the production app.
func NewRoutedMembership(ctx context.Context, store *nextpinlocal.EncryptedAuthorityCheckpointStore, host, control, data string, publication nextfixtureoci.LocalFixturePublicationBudget, request *RoutedMembershipAccess, b nexttrust.CandidateFixtureBudget, identity CandidateScaleIdentityProvider, signer CandidateSignedMembershipSigner) (*ScaleStatusSession, error) {
	if store == nil || request == nil || request.Expected == nil || request.Access.Identity != nil || identity == nil || signer == nil || len(request.Card) == 0 || len(request.Card) > nexttrust.CandidateSignedCheckpointMaxBytes || publication.Roots.MaxRoots <= 0 || len(request.KnownJoins) > publication.Roots.MaxRoots {
		return nil, artifact.ErrInvalid
	}
	expected := *request.Expected
	card := bytes.Clone(request.Card)
	known := slices.Clone(request.KnownJoins)
	access := request.Access
	local, err := readRoutedLocalStart(ctx, store, card, &expected, len(known))
	if err != nil {
		return nil, err
	}

	access.Identity, err = identity(ctx)
	if err != nil {
		return nil, err
	}
	if access.Identity == nil {
		return nil, artifact.ErrAuthority
	}
	transport, err := nextfixtureoci.NewLocalReadTransport(host, control, data)
	if err != nil {
		return nil, err
	}
	restored, err := nexttrust.RestoreCandidateRoutedAuthorityCheckpoint(ctx, transport, &access, &expected, card, local.raw, publication.Roots, b)
	if err != nil {
		return nil, err
	}
	if local.priorState != nil && local.state != *local.priorState {
		// The current signed digest already binds the complete exact
		// pending wrapper. Re-open the embedded prior independently;
		// do not infer previous authority from current membership.
		restored, err = nexttrust.RestoreCandidateRoutedAuthorityCheckpoint(ctx, transport, &access, local.priorState, card, local.priorRaw, publication.Roots, b)
		if err != nil {
			return nil, err
		}
	}
	projection, err := nexttrust.ProjectCandidateRoutedServiceContext(restored, &access, known)
	if err != nil {
		return nil, err
	}
	adapter := &routedMembershipStore{store: store, card: card, identity: local.state.Value, signer: signer}
	svc, err := newService(adapter, host, control, data, projection.Bindings, publication)
	if err != nil {
		return nil, err
	}
	svc.signed = true
	svc.routed = adapter
	session, err := NewScaleStatusSession(svc, &ScaleWorkspaceAccess{Initial: &projection.Initial, Prior: projection.Prior, PriorRoutes: projection.Routes, MaxRoutes: projection.MaxRoutes}, b, identity)
	if err != nil {
		return nil, err
	}
	if err = verifyRoutedSessionLocal(ctx, session, projection.KnownJoins, local); err != nil {
		return nil, err
	}
	return session, nil
}

type routedLocalStart struct {
	state      nexttrust.CandidatePinState
	pending    *nexttrust.CandidateIssuance
	raw        []byte
	priorState *nexttrust.CandidatePinState
	priorRaw   []byte
	digest     nexttrust.CandidateLocalDigest
}

func readRoutedLocalStart(ctx context.Context, store *nextpinlocal.EncryptedAuthorityCheckpointStore, card []byte, expected *nexttrust.CandidatePinState, knownCount int) (*routedLocalStart, error) {
	local, err := store.Read(ctx, card, expected)
	if err != nil {
		return nil, err
	}
	state, err := local.State()
	if err != nil {
		return nil, err
	}
	recovery, err := store.ReadRecovery(ctx, card)
	if err != nil && !errors.Is(err, nextpinlocal.ErrNoCandidateIssuance) {
		return nil, err
	}
	raw, err := local.Wire()
	if err != nil {
		return nil, err
	}
	out := &routedLocalStart{state: state, raw: raw}
	if recovery == nil {
		return out, nil
	}
	prior, next := recovery.Pending.Positions()
	if (state.Value != prior && state.Value != next) || knownCount == 0 {
		return nil, nexttrust.ErrCandidatePinLink
	}
	priorState, err := recovery.Prior.State()
	if err != nil {
		return nil, err
	}
	priorRaw, err := recovery.Prior.Wire()
	if err != nil {
		return nil, err
	}
	if priorState.Value != prior {
		return nil, nexttrust.ErrCandidatePinLink
	}
	out.pending = recovery.Pending
	out.priorState = &priorState
	out.priorRaw = priorRaw
	out.digest = recovery.Digest
	return out, nil
}
func verifyRoutedSessionLocal(ctx context.Context, session *ScaleStatusSession, joins []nexttrust.CandidateFixtureLocator, start *routedLocalStart) error {
	recovery, err := session.ApprovalRecovery(ctx)
	if err != nil {
		return err
	}
	if recovery.LocalGeneration != start.state.LocalGeneration || (recovery.Phase == ScaleApprovalReady) != (start.pending == nil) {
		return nexttrust.ErrCandidateIssuanceConflict
	}
	if err = verifyBootstrapKnownJoins(ctx, session, joins, start.pending != nil); err != nil {
		return err
	}
	local, err := session.service.store.Read(ctx)
	if err != nil {
		return err
	}
	if *local != start.state {
		return nexttrust.ErrCandidatePinGeneration
	}
	routed := session.service.routed
	exact, err := routed.store.ReadRecovery(ctx, routed.card)
	if start.pending == nil {
		if !errors.Is(err, nextpinlocal.ErrNoCandidateIssuance) {
			if err != nil {
				return err
			}
			return nexttrust.ErrCandidateIssuanceConflict
		}
	} else if err != nil || exact.Digest != start.digest || !start.pending.SamePendingWire(exact.Pending) {
		return nexttrust.ErrCandidateIssuanceConflict
	}
	return nil
}

func (s *routedMembershipStore) matchesIdentity(v *nexttrust.CandidatePinValue) bool {
	i := &s.identity
	return v.Workspace == i.Workspace && v.Scope == i.Scope && v.Device == i.Device && v.Root == i.Root && v.Grant == i.Grant && v.Term == i.Term
}
func (s *routedMembershipStore) Read(ctx context.Context) (*nexttrust.CandidatePinState, error) {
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
func (s *routedMembershipStore) ReadIssuance(ctx context.Context) (*nexttrust.CandidateIssuance, error) {
	return s.store.ReadIssuance(ctx, s.card)
}
func (s *routedMembershipStore) StageIssuance(ctx context.Context, p *nexttrust.VerifiedCandidateIssuance, expected uint64) (*nexttrust.CandidateIssuance, error) {
	prior, _, err := p.Positions()
	if err != nil {
		return nil, err
	}
	if !s.matchesIdentity(&prior) {
		return nil, nexttrust.ErrCandidatePinIdentity
	}
	return s.store.StageIssuance(ctx, p, s.card, expected)
}

// The ordinary interface completion is deliberately only the
// independently reverified already-next cleanup path in routed mode.
func (s *routedMembershipStore) CompleteIssuance(ctx context.Context, receipt *nexttrust.CandidatePinReceipt, expected uint64) (*nexttrust.CandidatePinState, error) {
	current, err := s.Read(ctx)
	if err != nil {
		return nil, err
	}
	_, changed, err := nexttrust.ApplyCandidatePin(current, receipt, expected)
	if err != nil {
		return nil, err
	}
	if changed {
		return nil, artifact.ErrInvalid
	}
	return s.completeChecked(ctx, receipt, nil, expected)
}
func (s *routedMembershipStore) completeChecked(ctx context.Context, receipt *nexttrust.CandidatePinReceipt, prepared *nexttrust.CandidateRoutedAuthorityCheckpoint, expected uint64) (*nexttrust.CandidatePinState, error) {
	value, err := receipt.Value()
	if err != nil {
		return nil, err
	}
	if !s.matchesIdentity(&value) {
		return nil, nexttrust.ErrCandidatePinIdentity
	}
	got, err := s.store.CompleteIssuance(ctx, receipt, prepared, s.card, expected)
	if err != nil {
		return nil, err
	}
	state, err := got.State()
	if err != nil {
		return nil, err
	}
	if state.Value != value {
		return nil, nextpinlocal.ErrReadbackMismatch
	}
	return &state, nil
}
