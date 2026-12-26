package nextpinlocal

import (
	"bytes"
	"context"
	"errors"
	"os"

	"github.com/enbu-net/enbu/pkg/artifact/nexttrust"
	"github.com/enbu-net/enbu/pkg/fsutil"
)

// SignedCheckpointStore is the explicit isolated signed local-state mode.
// It uses the same *single* authoritative candidate pin filename and lock,
// not a second mirror state file. Existing v1 pin files are not silently
// converted, and the existing Store cannot read this new local format.
// Private signer and remote access stay outside this filesystem shell.
type SignedCheckpointStore struct{ store *Store }
type signedCheckpointHooks struct{ beforeReplace, afterReplace func() error }

func OpenSignedCheckpoint(directory string) (*SignedCheckpointStore, error) {
	s, err := Open(directory)
	if err != nil {
		return nil, err
	}
	return &SignedCheckpointStore{store: s}, nil
}
func (s *SignedCheckpointStore) Close() error { return s.store.Close() }

// Read authenticates the complete canonical envelope with the supplied
// actual pinned authority card. A caller must independently establish
// that card in the accepted context. The result is a local read
// observation, not a new pin receipt or proof of monotonicity.
func (s *SignedCheckpointStore) Read(ctx context.Context, card []byte, expected *nexttrust.CandidatePinState) (*nexttrust.CandidateSignedLocalCheckpoint, error) {
	lock, err := s.store.lock(ctx)
	if err != nil {
		return nil, err
	}
	defer func() { _ = lock.Close() }()
	return s.readLocked(card, expected)
}
func (s *SignedCheckpointStore) readLocked(card []byte, expected *nexttrust.CandidatePinState) (*nexttrust.CandidateSignedLocalCheckpoint, error) {
	raw, err := s.store.readRegular(pinName, nexttrust.CandidateSignedCheckpointMaxBytes, ErrNoCandidatePin)
	if err != nil {
		return nil, err
	}
	return nexttrust.VerifyCandidateSignedLocalCheckpoint(raw, card, expected)
}

// Commit is compare-and-replace of one complete signed candidate pin and
// own-observation envelope. It cannot accept a local decoded observation
// as commit evidence. Pending issuance requires its separate exact
// completion protocol and is refused by this ordinary commit.
func (s *SignedCheckpointStore) Commit(ctx context.Context, receipt *nexttrust.CandidatePinReceipt, prepared *nexttrust.CandidateSignedLocalCheckpoint, card []byte, expected uint64) (*nexttrust.CandidateSignedLocalCheckpoint, error) {
	return s.commit(ctx, receipt, prepared, card, expected, nil)
}
func (s *SignedCheckpointStore) commit(ctx context.Context, receipt *nexttrust.CandidatePinReceipt, prepared *nexttrust.CandidateSignedLocalCheckpoint, card []byte, expected uint64, hooks *signedCheckpointHooks) (*nexttrust.CandidateSignedLocalCheckpoint, error) {
	if receipt.IsScaleOrdinary() {
		return nil, nexttrust.ErrHandoverUnsupported
	}
	lock, err := s.store.lock(ctx)
	if err != nil {
		return nil, err
	}
	defer func() { _ = lock.Close() }()
	if _, err = s.store.root.Lstat(issuanceName); err == nil {
		return nil, ErrCandidateIssuancePending
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	return s.commitLocked(ctx, lock, receipt, prepared, card, expected, hooks)
}
func (s *SignedCheckpointStore) commitLocked(ctx context.Context, lock *fsutil.Lock, receipt *nexttrust.CandidatePinReceipt, prepared *nexttrust.CandidateSignedLocalCheckpoint, card []byte, expected uint64, hooks *signedCheckpointHooks) (*nexttrust.CandidateSignedLocalCheckpoint, error) {
	current, err := s.readLocked(card, nil)
	if err != nil && !errors.Is(err, ErrNoCandidatePin) {
		return nil, err
	}
	var prior *nexttrust.CandidatePinState
	if current != nil {
		p, e := current.State()
		if e != nil {
			return nil, e
		}
		prior = &p
	}
	next, changed, err := nexttrust.ApplyCandidatePin(prior, receipt, expected)
	if err != nil {
		return nil, err
	}
	if !changed {
		return current, nil
	}
	if err = nexttrust.CheckCandidateSignedCheckpointCommit(prepared, receipt, next); err != nil {
		return nil, err
	}
	raw, err := prepared.Wire()
	if err != nil {
		return nil, err
	}
	if _, err = nexttrust.VerifyCandidateSignedLocalCheckpoint(raw, card, next); err != nil {
		return nil, err
	}
	return s.writeLocked(ctx, lock, raw, card, next, hooks)
}
func (s *SignedCheckpointStore) writeLocked(ctx context.Context, lock *fsutil.Lock, raw, card []byte, next *nexttrust.CandidatePinState, hooks *signedCheckpointHooks) (*nexttrust.CandidateSignedLocalCheckpoint, error) {
	if err := s.store.writeCheckpointEnvelopeLocked(ctx, lock, raw, hooks); err != nil {
		return nil, err
	}
	readback, err := s.readLocked(card, next)
	if err != nil {
		return nil, err
	}
	actual, err := readback.Wire()
	if err != nil {
		return nil, err
	}
	if !bytes.Equal(actual, raw) {
		return nil, ErrReadbackMismatch
	}
	return readback, nil
}

// writeCheckpointEnvelopeLocked is the shared candidate-only atomic
// replacement boundary for the two explicit signed local formats.
// The caller verifies and reads back its own distinct typed envelope.
func (s *Store) writeCheckpointEnvelopeLocked(ctx context.Context, lock *fsutil.Lock, raw []byte, hooks *signedCheckpointHooks) error {
	opts := fsutil.AtomicOptions{BeforeRename: func() error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if hooks != nil && hooks.beforeReplace != nil {
			if err := hooks.beforeReplace(); err != nil {
				return err
			}
		}
		return s.checkLock(lock)
	}}
	if err := fsutil.WriteFileAtomicRootWith(s.root, pinName, raw, 0o600, opts); err != nil {
		return err
	}
	if hooks != nil && hooks.afterReplace != nil {
		if err := hooks.afterReplace(); err != nil {
			return err
		}
	}
	return nil
}
