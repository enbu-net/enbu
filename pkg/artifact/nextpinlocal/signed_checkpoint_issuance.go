package nextpinlocal

import (
	"bytes"
	"context"
	"errors"

	"github.com/enbu-net/enbu/pkg/artifact/nexttrust"
	"github.com/enbu-net/enbu/pkg/fsutil"
)

// ReadIssuance returns untrusted persisted pending bytes. The caller
// must re-establish actual checked intent/publication readback; this
// local store never contacts the provider or infers success.
func (s *SignedCheckpointStore) ReadIssuance(ctx context.Context) (*nexttrust.CandidateIssuance, error) {
	p, err := s.store.ReadIssuance(ctx)
	if err == nil && p.IsScaleOrdinary() {
		return nil, nexttrust.ErrHandoverUnsupported
	}
	return p, err
}

// StageIssuance stages the exact verified candidate intent before any
// publication, under the signed pin's same OS lock and prior generation.
func (s *SignedCheckpointStore) StageIssuance(ctx context.Context, p *nexttrust.VerifiedCandidateIssuance, card []byte, expected uint64) (*nexttrust.CandidateIssuance, error) {
	return s.stageIssuance(ctx, p, card, expected, nil)
}
func (s *SignedCheckpointStore) stageIssuance(ctx context.Context, p *nexttrust.VerifiedCandidateIssuance, card []byte, expected uint64, beforeReplace func() error) (*nexttrust.CandidateIssuance, error) {
	raw, err := p.Wire()
	if err != nil {
		return nil, err
	}
	pending, err := nexttrust.DecodeCandidateIssuance(raw, nexttrust.MaxCandidateIssuanceBytes)
	if err != nil {
		return nil, err
	}
	if pending.IsScaleOrdinary() {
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
	return s.store.stageCheckpointPendingLocked(ctx, lock, pending, raw, beforeReplace)
}

// CompleteIssuance requires actual independently verified publication
// receipt matching this exact pending plan. The signed checkpoint is
// atomically replaced/read back first; only then may the exact unchanged
// pending file be removed. An interrupted cleanup reuses the exact
// verified next position, never an asserted success or decoded proof.
func (s *SignedCheckpointStore) CompleteIssuance(ctx context.Context, receipt *nexttrust.CandidatePinReceipt, prepared *nexttrust.CandidateSignedLocalCheckpoint, card []byte, expected uint64) (*nexttrust.CandidateSignedLocalCheckpoint, error) {
	return s.completeIssuance(ctx, receipt, prepared, card, expected, nil)
}
func (s *SignedCheckpointStore) completeIssuance(ctx context.Context, receipt *nexttrust.CandidatePinReceipt, prepared *nexttrust.CandidateSignedLocalCheckpoint, card []byte, expected uint64, hooks *signedCheckpointHooks) (*nexttrust.CandidateSignedLocalCheckpoint, error) {
	if receipt.IsScaleOrdinary() {
		return nil, nexttrust.ErrHandoverUnsupported
	}
	lock, err := s.store.lock(ctx)
	if err != nil {
		return nil, err
	}
	defer func() { _ = lock.Close() }()
	pending, err := s.store.readIssuanceLocked()
	if errors.Is(err, ErrNoCandidateIssuance) {
		return s.completedSignedIssuance(receipt, card, expected)
	}
	if err != nil {
		return nil, err
	}
	if pending.IsScaleOrdinary() {
		return nil, nexttrust.ErrHandoverUnsupported
	}
	if !nexttrust.MatchesCandidateIssuance(pending, receipt) {
		return nil, nexttrust.ErrCandidateIssuanceConflict
	}
	got, err := s.commitLocked(ctx, lock, receipt, prepared, card, expected, hooks)
	if err != nil {
		return nil, err
	}
	state, err := got.State()
	if err != nil {
		return nil, err
	}
	_, next := pending.Positions()
	if state.Value != next {
		return nil, ErrReadbackMismatch
	}
	if err = s.store.removeCheckpointPendingLocked(ctx, lock, pending); err != nil {
		return nil, err
	}
	return got, nil
}
func (s *SignedCheckpointStore) completedSignedIssuance(receipt *nexttrust.CandidatePinReceipt, card []byte, expected uint64) (*nexttrust.CandidateSignedLocalCheckpoint, error) {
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
	return current, nil
}

func (s *Store) stageCheckpointPendingLocked(ctx context.Context, lock *fsutil.Lock, pending *nexttrust.CandidateIssuance, raw []byte, beforeReplace func() error) (*nexttrust.CandidateIssuance, error) {
	current, err := s.readIssuanceLocked()
	if err == nil {
		if !bytes.Equal(raw, current.Wire()) {
			return nil, nexttrust.ErrCandidateIssuanceConflict
		}
		return current, nil
	}
	if !errors.Is(err, ErrNoCandidateIssuance) {
		return nil, err
	}
	opts := fsutil.AtomicOptions{BeforeRename: func() error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if beforeReplace != nil {
			if err := beforeReplace(); err != nil {
				return err
			}
		}
		return s.checkLock(lock)
	}}
	if err = fsutil.WriteFileAtomicRootWith(s.root, issuanceName, raw, 0o600, opts); err != nil {
		return nil, err
	}
	readback, err := s.readIssuanceLocked()
	if err != nil {
		return nil, err
	}
	if !bytes.Equal(raw, readback.Wire()) || !bytes.Equal(pending.Wire(), readback.Wire()) {
		return nil, ErrReadbackMismatch
	}
	return readback, nil
}

func (s *Store) removeCheckpointPendingLocked(ctx context.Context, lock *fsutil.Lock, pending *nexttrust.CandidateIssuance) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := s.checkLock(lock); err != nil {
		return err
	}
	current, err := s.readIssuanceLocked()
	if err != nil {
		return err
	}
	if !bytes.Equal(current.Wire(), pending.Wire()) {
		return nexttrust.ErrCandidateIssuanceConflict
	}
	if err = s.root.Remove(issuanceName); err != nil {
		return err
	}
	if dir, e := s.root.Open("."); e == nil {
		_ = dir.Sync()
		_ = dir.Close()
	}
	return nil
}
