package nextpinlocal

import (
	"bytes"
	"context"
	"crypto/sha512"
	"errors"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/nexttrust"
	"github.com/enbu-net/enbu/pkg/fsutil"
)

const routedPendingVersion = 1
const maxRoutedPendingBytes = nexttrust.MaxCandidateIssuanceBytes + nexttrust.CandidateLocalAuthorityMaxBytes + 4096

// This explicit local wrapper preserves exact existing pending bytes
// and prior signed/encrypted checkpoint bytes in one atomic file.
// Its checksums are corruption checks, not a disk authentication MAC.
type routedPendingWire struct {
	_                          struct{} `cbor:",toarray"`
	Version                    uint64
	PriorPin                   nexttrust.CandidatePinState
	PendingDigest, PriorDigest nexttrust.CandidateLocalDigest
	Pending, Prior             []byte
}
type routedPendingState struct {
	wire     []byte
	pending  *nexttrust.CandidateIssuance
	prior    *nexttrust.CandidateRoutedAuthorityCheckpoint
	priorPin nexttrust.CandidatePinState
	digest   nexttrust.CandidateLocalDigest
}

// CandidateRoutedPendingRecovery exposes untrusted pending bytes and
// independently card-authenticated prior local observation only. It is
// not a reconstructed prior authority, selection or publication receipt.
type CandidateRoutedPendingRecovery struct {
	Pending *nexttrust.CandidateIssuance
	Prior   *nexttrust.CandidateRoutedAuthorityCheckpoint
	Digest  nexttrust.CandidateLocalDigest
}

func encodeRoutedPending(pending, prior []byte, state *nexttrust.CandidatePinState) ([]byte, error) {
	if state == nil || len(pending) == 0 || len(pending) > nexttrust.MaxCandidateIssuanceBytes || len(prior) == 0 || len(prior) > nexttrust.CandidateLocalAuthorityMaxBytes {
		return nil, artifact.ErrInvalid
	}
	return artifact.EncodeBounded(&routedPendingWire{Version: routedPendingVersion, PriorPin: *state, PendingDigest: nexttrust.CandidateLocalDigest(sha512.Sum384(pending)), PriorDigest: nexttrust.CandidateLocalDigest(sha512.Sum384(prior)), Pending: pending, Prior: prior}, maxRoutedPendingBytes)
}
func decodeRoutedPending(raw, card []byte) (*routedPendingState, error) {
	var body routedPendingWire
	if err := artifact.DecodeBounded(raw, &body, maxRoutedPendingBytes); err != nil {
		return nil, err
	}
	if body.Version != routedPendingVersion || len(body.Pending) == 0 || len(body.Pending) > nexttrust.MaxCandidateIssuanceBytes || len(body.Prior) == 0 || len(body.Prior) > nexttrust.CandidateLocalAuthorityMaxBytes ||
		body.PendingDigest != nexttrust.CandidateLocalDigest(sha512.Sum384(body.Pending)) || body.PriorDigest != nexttrust.CandidateLocalDigest(sha512.Sum384(body.Prior)) {
		return nil, artifact.ErrInvalid
	}
	p, err := nexttrust.DecodeCandidateIssuance(body.Pending, nexttrust.MaxCandidateIssuanceBytes)
	if err != nil {
		return nil, err
	}
	if !p.IsScaleAdmission() {
		return nil, nexttrust.ErrHandoverUnsupported
	}
	prior, err := nexttrust.VerifyCandidateRoutedAuthorityCheckpoint(body.Prior, card, &body.PriorPin)
	if err != nil {
		return nil, err
	}
	expected, _ := p.Positions()
	if body.PriorPin.Value != expected || body.PriorPin.LocalGeneration != expected.Sequence+1 {
		return nil, nexttrust.ErrCandidatePinLink
	}
	return &routedPendingState{wire: raw, pending: p, prior: prior, priorPin: body.PriorPin, digest: nexttrust.CandidateLocalDigest(sha512.Sum384(raw))}, nil
}
func (s *EncryptedAuthorityCheckpointStore) readRoutedPendingLocked(card []byte) (*routedPendingState, error) {
	raw, err := s.store.readRegular(issuanceName, maxRoutedPendingBytes, ErrNoCandidateIssuance)
	if err != nil {
		return nil, err
	}
	return decodeRoutedPending(raw, card)
}

func (s *EncryptedAuthorityCheckpointStore) ReadRecovery(ctx context.Context, card []byte) (*CandidateRoutedPendingRecovery, error) {
	lock, err := s.store.lock(ctx)
	if err != nil {
		return nil, err
	}
	defer func() { _ = lock.Close() }()
	pending, err := s.readRoutedPendingLocked(card)
	if err != nil {
		return nil, err
	}
	current, err := s.readLocked(card, nil)
	if err != nil {
		return nil, err
	}
	if err = validateRoutedPendingPosition(current, pending); err != nil {
		return nil, err
	}
	return &CandidateRoutedPendingRecovery{Pending: pending.pending, Prior: pending.prior, Digest: pending.digest}, nil
}

func validateRoutedPendingPosition(current *nexttrust.CandidateRoutedAuthorityCheckpoint, pending *routedPendingState) error {
	state, err := current.State()
	if err != nil {
		return err
	}
	prior, next := pending.pending.Positions()
	if state.Value == prior {
		if state != pending.priorPin {
			return nexttrust.ErrCandidatePinGeneration
		}
		currentWire, e := current.Wire()
		if e != nil {
			return e
		}
		priorWire, e := pending.prior.Wire()
		if e != nil {
			return e
		}
		if !bytes.Equal(currentWire, priorWire) {
			return nexttrust.ErrCandidateIssuanceConflict
		}
		return nil
	}
	if state.Value != next || state.LocalGeneration != pending.priorPin.LocalGeneration+1 {
		return nexttrust.ErrCandidatePinLink
	}
	// New position must authenticate the exact staged wrapper, not
	// simply have a matching logical pin. An unsigned checksum is not
	// sufficient to reconstruct original local intent after replacement.
	if digest, ok := current.OutboxDigest(); !ok || digest != pending.digest {
		return nexttrust.ErrCandidateIssuanceConflict
	}
	return nil
}

func (s *EncryptedAuthorityCheckpointStore) stageRoutedPendingLocked(ctx context.Context, lock *fsutil.Lock, current *nexttrust.CandidateRoutedAuthorityCheckpoint, p *nexttrust.CandidateIssuance, card []byte, raw []byte, beforeReplace func() error) (*nexttrust.CandidateIssuance, error) {
	existing, err := s.readRoutedPendingLocked(card)
	if err == nil {
		if e := validateRoutedPendingPosition(current, existing); e != nil {
			return nil, e
		}
		if !p.SamePendingWire(existing.pending) {
			return nil, nexttrust.ErrCandidateIssuanceConflict
		}
		return existing.pending, nil
	}
	if !errors.Is(err, ErrNoCandidateIssuance) {
		return nil, err
	}
	prior, err := current.Wire()
	if err != nil {
		return nil, err
	}
	state, err := current.State()
	if err != nil {
		return nil, err
	}
	wrapper, err := encodeRoutedPending(raw, prior, &state)
	if err != nil {
		return nil, err
	}
	opts := fsutil.AtomicOptions{BeforeRename: func() error {
		if e := ctx.Err(); e != nil {
			return e
		}
		if beforeReplace != nil {
			if e := beforeReplace(); e != nil {
				return e
			}
		}
		return s.store.checkLock(lock)
	}}
	if err = fsutil.WriteFileAtomicRootWith(s.store.root, issuanceName, wrapper, 0o600, opts); err != nil {
		return nil, err
	}
	after, err := s.readRoutedPendingLocked(card)
	if err != nil {
		return nil, err
	}
	if !bytes.Equal(after.wire, wrapper) {
		return nil, ErrReadbackMismatch
	}
	return after.pending, nil
}
func (s *EncryptedAuthorityCheckpointStore) removeRoutedPendingLocked(ctx context.Context, lock *fsutil.Lock, pending *routedPendingState, card []byte) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := s.store.checkLock(lock); err != nil {
		return err
	}
	current, err := s.readRoutedPendingLocked(card)
	if err != nil {
		return err
	}
	if !bytes.Equal(current.wire, pending.wire) {
		return nexttrust.ErrCandidateIssuanceConflict
	}
	if err = s.store.root.Remove(issuanceName); err != nil {
		return err
	}
	if dir, e := s.store.root.Open("."); e == nil {
		_ = dir.Sync()
		_ = dir.Close()
	}
	return nil
}
