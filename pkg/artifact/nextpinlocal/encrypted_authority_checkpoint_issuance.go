package nextpinlocal

import (
	"context"
	"errors"

	"github.com/enbu-net/enbu/pkg/artifact/nexttrust"
)

// ReadIssuance returns untrusted persisted pending bytes. The caller
// must re-establish actual checked intent/publication readback; this
// local store never contacts the provider or infers success.
func (s *EncryptedAuthorityCheckpointStore) ReadIssuance(ctx context.Context, card []byte) (*nexttrust.CandidateIssuance, error) {
	recovery, err := s.ReadRecovery(ctx, card)
	if err != nil {
		return nil, err
	}
	return recovery.Pending, nil
}

// StageIssuance stages the exact verified candidate intent before any
// publication, under the signed pin's same OS lock and prior generation.
func (s *EncryptedAuthorityCheckpointStore) StageIssuance(ctx context.Context, p *nexttrust.VerifiedCandidateIssuance, card []byte, expected uint64) (*nexttrust.CandidateIssuance, error) {
	return s.stageIssuance(ctx, p, card, expected, nil)
}
func (s *EncryptedAuthorityCheckpointStore) stageIssuance(ctx context.Context, p *nexttrust.VerifiedCandidateIssuance, card []byte, expected uint64, beforeReplace func() error) (*nexttrust.CandidateIssuance, error) {
	raw, err := p.Wire()
	if err != nil {
		return nil, err
	}
	pending, err := nexttrust.DecodeCandidateIssuance(raw, nexttrust.MaxCandidateIssuanceBytes)
	if err != nil {
		return nil, err
	}
	if !pending.IsScaleAdmission() {
		return nil, nexttrust.ErrHandoverUnsupported
	}
	lock, err := s.store.lock(ctx)
	if err != nil {
		return nil, err
	}
	defer func() { _ = lock.Close() }()
	current, err := s.readLocked(card, nil)
	if err != nil {
		return nil, err
	}
	state, err := current.State()
	if err != nil {
		return nil, err
	}
	prior, _ := pending.Positions()
	if state.LocalGeneration != expected {
		return nil, nexttrust.ErrCandidatePinGeneration
	}
	if state.Value != prior {
		return nil, nexttrust.ErrCandidatePinLink
	}
	return s.stageRoutedPendingLocked(ctx, lock, current, pending, card, raw, beforeReplace)
}

// CompleteIssuance requires actual independently verified publication
// receipt matching this exact pending plan. The signed checkpoint is
// atomically replaced/read back first; only then may the exact unchanged
// pending file be removed. An interrupted cleanup reuses the exact
// verified next position, never an asserted success or decoded proof.
func (s *EncryptedAuthorityCheckpointStore) CompleteIssuance(ctx context.Context, receipt *nexttrust.CandidatePinReceipt, prepared *nexttrust.CandidateRoutedAuthorityCheckpoint, card []byte, expected uint64) (*nexttrust.CandidateRoutedAuthorityCheckpoint, error) {
	return s.completeIssuance(ctx, receipt, prepared, card, expected, nil)
}
func (s *EncryptedAuthorityCheckpointStore) completeIssuance(ctx context.Context, receipt *nexttrust.CandidatePinReceipt, prepared *nexttrust.CandidateRoutedAuthorityCheckpoint, card []byte, expected uint64, hooks *signedCheckpointHooks) (*nexttrust.CandidateRoutedAuthorityCheckpoint, error) {
	if receipt.IsScaleOrdinary() {
		return nil, nexttrust.ErrHandoverUnsupported
	}
	lock, err := s.store.lock(ctx)
	if err != nil {
		return nil, err
	}
	defer func() { _ = lock.Close() }()
	pending, err := s.readRoutedPendingLocked(card)
	if errors.Is(err, ErrNoCandidateIssuance) {
		return s.completedEncryptedIssuance(receipt, card, expected)
	}
	if err != nil {
		return nil, err
	}
	if !nexttrust.MatchesCandidateIssuance(pending.pending, receipt) {
		return nil, nexttrust.ErrCandidateIssuanceConflict
	}
	current, err := s.readLocked(card, nil)
	if err != nil {
		return nil, err
	}
	if err = validateRoutedPendingPosition(current, pending); err != nil {
		return nil, err
	}
	state, err := current.State()
	if err != nil {
		return nil, err
	}
	prior, next := pending.pending.Positions()
	if state.Value == prior {
		if digest, ok := prepared.OutboxDigest(); !ok || digest != pending.digest {
			return nil, nexttrust.ErrCandidateIssuanceConflict
		}
	}
	got, err := s.commitLocked(ctx, lock, receipt, prepared, card, expected, hooks)
	if err != nil {
		return nil, err
	}
	state, err = got.State()
	if err != nil {
		return nil, err
	}
	if digest, ok := got.OutboxDigest(); !ok || digest != pending.digest || state.Value != next {
		return nil, ErrReadbackMismatch
	}
	if err = s.removeRoutedPendingLocked(ctx, lock, pending, card); err != nil {
		return nil, err
	}
	return got, nil
}
func (s *EncryptedAuthorityCheckpointStore) completedEncryptedIssuance(receipt *nexttrust.CandidatePinReceipt, card []byte, expected uint64) (*nexttrust.CandidateRoutedAuthorityCheckpoint, error) {
	current, err := s.readLocked(card, nil)
	if err != nil {
		return nil, err
	}
	state, err := current.State()
	if err != nil {
		return nil, err
	}
	v, err := receipt.Value()
	if err != nil {
		return nil, err
	}
	if state.LocalGeneration != expected {
		return nil, nexttrust.ErrCandidatePinGeneration
	}
	if state.Value != v || v.Sequence == 0 {
		return nil, ErrNoCandidateIssuance
	}
	if _, e := receipt.ScaleAuthority(); e != nil {
		return nil, ErrNoCandidateIssuance
	}
	return current, nil
}
