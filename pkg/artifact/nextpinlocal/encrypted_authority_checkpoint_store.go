package nextpinlocal

import (
	"bytes"
	"context"
	"errors"
	"os"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/nexttrust"
	"github.com/enbu-net/enbu/pkg/fsutil"
)

// EncryptedAuthorityCheckpointStore is the explicit isolated encrypted administrator state mode.
// It uses the same *single* authoritative candidate pin filename and lock,
// not a second mirror state file. Other candidate pin formats are not silently converted or overwritten.
// Private signer and remote access stay outside this filesystem shell.
type EncryptedAuthorityCheckpointStore struct{ store *Store }

func OpenEncryptedAuthorityCheckpoint(directory string) (*EncryptedAuthorityCheckpointStore, error) {
	s, err := Open(directory)
	if err != nil {
		return nil, err
	}
	return &EncryptedAuthorityCheckpointStore{store: s}, nil
}
func (s *EncryptedAuthorityCheckpointStore) Close() error { return s.store.Close() }

// Read authenticates the complete canonical envelope with the supplied
// actual pinned authority card. A caller must independently establish
// that card in the accepted context. The result is a local read
// observation, not a new pin receipt, authority proof or proof of monotonicity.
func (s *EncryptedAuthorityCheckpointStore) Read(ctx context.Context, card []byte, expected *nexttrust.CandidatePinState) (*nexttrust.CandidateRoutedAuthorityCheckpoint, error) {
	lock, err := s.store.lock(ctx)
	if err != nil {
		return nil, err
	}
	defer func() { _ = lock.Close() }()
	return s.readLocked(card, expected)
}
func (s *EncryptedAuthorityCheckpointStore) readLocked(card []byte, expected *nexttrust.CandidatePinState) (*nexttrust.CandidateRoutedAuthorityCheckpoint, error) {
	raw, err := s.store.readRegular(pinName, nexttrust.CandidateLocalAuthorityMaxBytes, ErrNoCandidatePin)
	if err != nil {
		return nil, err
	}
	return nexttrust.VerifyCandidateRoutedAuthorityCheckpoint(raw, card, expected)
}

// Commit is compare-and-replace of one complete signed candidate pin and
// encrypted authority baseline with signed resolver witness. It cannot accept a local decoded observation
// as commit evidence. Pending issuance requires its separate exact
// completion protocol and is refused by this ordinary commit.
func (s *EncryptedAuthorityCheckpointStore) Commit(ctx context.Context, receipt *nexttrust.CandidatePinReceipt, prepared *nexttrust.CandidateRoutedAuthorityCheckpoint, card []byte, expected uint64) (*nexttrust.CandidateRoutedAuthorityCheckpoint, error) {
	return s.commit(ctx, receipt, prepared, card, expected, nil)
}
func (s *EncryptedAuthorityCheckpointStore) commit(ctx context.Context, receipt *nexttrust.CandidatePinReceipt, prepared *nexttrust.CandidateRoutedAuthorityCheckpoint, card []byte, expected uint64, hooks *signedCheckpointHooks) (*nexttrust.CandidateRoutedAuthorityCheckpoint, error) {
	if receipt.IsScaleOrdinary() {
		return nil, nexttrust.ErrHandoverUnsupported
	}
	if _, bound := prepared.OutboxDigest(); bound {
		return nil, artifact.ErrInvalid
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
func (s *EncryptedAuthorityCheckpointStore) commitLocked(ctx context.Context, lock *fsutil.Lock, receipt *nexttrust.CandidatePinReceipt, prepared *nexttrust.CandidateRoutedAuthorityCheckpoint, card []byte, expected uint64, hooks *signedCheckpointHooks) (*nexttrust.CandidateRoutedAuthorityCheckpoint, error) {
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
	if err = nexttrust.CheckCandidateRoutedAuthorityCheckpointCommit(prepared, receipt, next); err != nil {
		return nil, err
	}
	raw, err := prepared.Wire()
	if err != nil {
		return nil, err
	}
	if _, err = nexttrust.VerifyCandidateRoutedAuthorityCheckpoint(raw, card, next); err != nil {
		return nil, err
	}
	return s.writeLocked(ctx, lock, raw, card, next, hooks)
}
func (s *EncryptedAuthorityCheckpointStore) writeLocked(ctx context.Context, lock *fsutil.Lock, raw, card []byte, next *nexttrust.CandidatePinState, hooks *signedCheckpointHooks) (*nexttrust.CandidateRoutedAuthorityCheckpoint, error) {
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
