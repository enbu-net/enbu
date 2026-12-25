package nextpinlocal

import (
	"bytes"
	"context"
	"errors"

	"github.com/enbu-net/enbu/pkg/artifact/nexttrust"
	"github.com/enbu-net/enbu/pkg/fsutil"
)

const issuanceName = "next-candidate-issuance.cbor"

var ErrNoCandidateIssuance = errors.New("candidate issuance not pending")
var ErrCandidateIssuancePending = errors.New("candidate issuance must complete through exact readback")

// ReadIssuance exposes untrusted persisted candidate bytes. It performs
// no publication. The caller must explicitly reverify them against the
// independently checked prior proof before a retry.
func (s *Store) ReadIssuance(ctx context.Context) (*nexttrust.CandidateIssuance, error) {
	lock, err := s.lock(ctx)
	if err != nil {
		return nil, err
	}
	defer func() { _ = lock.Close() }()
	return s.readIssuanceLocked()
}
func (s *Store) readIssuanceLocked() (*nexttrust.CandidateIssuance, error) {
	raw, err := s.readRegular(issuanceName, nexttrust.MaxCandidateIssuanceBytes, ErrNoCandidateIssuance)
	if err != nil {
		return nil, err
	}
	return nexttrust.DecodeCandidateIssuance(raw, nexttrust.MaxCandidateIssuanceBytes)
}

// StageIssuance atomically writes the exact verified signed/encrypted
// plan before the caller publishes anything. It serializes with the
// candidate pin, refuses another plan for the same position, and has
// no transport or key access.
func (s *Store) StageIssuance(ctx context.Context, p *nexttrust.VerifiedCandidateIssuance, expected uint64) (*nexttrust.CandidateIssuance, error) {
	return s.stageIssuance(ctx, p, expected, nil)
}
func (s *Store) stageIssuance(ctx context.Context, p *nexttrust.VerifiedCandidateIssuance, expected uint64, beforeRename func() error) (*nexttrust.CandidateIssuance, error) {
	raw, err := p.Wire()
	if err != nil {
		return nil, err
	}
	pending, err := nexttrust.DecodeCandidateIssuance(raw, nexttrust.MaxCandidateIssuanceBytes)
	if err != nil {
		return nil, err
	}
	prior, _ := pending.Positions()
	lock, err := s.lock(ctx)
	if err != nil {
		return nil, err
	}
	defer func() { _ = lock.Close() }()
	current, err := s.readLocked()
	if err != nil {
		return nil, err
	}
	if current.LocalGeneration != expected {
		return nil, nexttrust.ErrCandidatePinGeneration
	}
	if current.Value != prior {
		return nil, nexttrust.ErrCandidatePinLink
	}
	existing, err := s.readIssuanceLocked()
	if err == nil {
		if !bytes.Equal(raw, existing.Wire()) {
			return nil, nexttrust.ErrCandidateIssuanceConflict
		}
		return existing, nil
	}
	if !errors.Is(err, ErrNoCandidateIssuance) {
		return nil, err
	}
	opts := fsutil.AtomicOptions{BeforeRename: func() error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if beforeRename != nil {
			if err := beforeRename(); err != nil {
				return err
			}
		}
		return s.checkLock(lock)
	}}
	if err := fsutil.WriteFileAtomicRootWith(s.root, issuanceName, raw, 0o600, opts); err != nil {
		return nil, err
	}
	readback, err := s.readIssuanceLocked()
	if err != nil {
		return nil, err
	}
	if !bytes.Equal(readback.Wire(), raw) {
		return nil, ErrReadbackMismatch
	}
	return readback, nil
}

// CompleteIssuance requires an actual independent signed/owned OCI
// verification receipt for exactly the staged root locators. First the
// candidate pin is atomically advanced and reread, then the outbox is
// removed. Interrupted cleanup retains the exact bytes for retry.
// There is no automatic publication or deletion of remote roots.
func (s *Store) CompleteIssuance(ctx context.Context, r *nexttrust.CandidatePinReceipt, expected uint64) (*nexttrust.CandidatePinState, error) {
	return s.completeIssuance(ctx, r, expected, nil)
}
func (s *Store) completeIssuance(ctx context.Context, r *nexttrust.CandidatePinReceipt, expected uint64, afterPin func() error) (*nexttrust.CandidatePinState, error) {
	lock, err := s.lock(ctx)
	if err != nil {
		return nil, err
	}
	defer func() { _ = lock.Close() }()
	pending, err := s.readIssuanceLocked()
	if errors.Is(err, ErrNoCandidateIssuance) {
		return s.completedIssuance(r, expected)
	}
	if err != nil {
		return nil, err
	}
	if !nexttrust.MatchesCandidateIssuance(pending, r) {
		return nil, nexttrust.ErrCandidateIssuanceConflict
	}
	state, err := s.commitLocked(ctx, lock, r, expected, nil)
	if err != nil {
		return nil, err
	}
	_, next := pending.Positions()
	if state == nil || state.Value != next {
		return nil, ErrReadbackMismatch
	}
	if afterPin != nil {
		if err := afterPin(); err != nil {
			return nil, err
		}
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := s.checkLock(lock); err != nil {
		return nil, err
	}
	current, err := s.readIssuanceLocked()
	if err != nil {
		return nil, err
	}
	if !bytes.Equal(current.Wire(), pending.Wire()) {
		return nil, nexttrust.ErrCandidateIssuanceConflict
	}
	if err := s.root.Remove(issuanceName); err != nil {
		return nil, err
	}
	// Best effort directory sync, identical limitation to rooted atomic
	// rename. If power loss resurrects pending bytes, exact pin recovery
	// remains idempotent; this does not claim power-loss durability.
	if dir, err := s.root.Open("."); err == nil {
		_ = dir.Sync()
		_ = dir.Close()
	}
	return state, nil
}

func (s *Store) completedIssuance(r *nexttrust.CandidatePinReceipt, expected uint64) (*nexttrust.CandidatePinState, error) {
	// Retry after successful cleanup is safe only at the exact
	// already-persisted position/generation. It cannot create a pin.
	current, e := s.readLocked()
	if e != nil {
		return nil, e
	}
	v, e := r.Value()
	if e != nil {
		return nil, e
	}
	if current.LocalGeneration != expected {
		return nil, nexttrust.ErrCandidatePinGeneration
	}
	if current.Value != v || v.Sequence != 1 {
		return nil, ErrNoCandidateIssuance
	}
	return current, nil
}
