// Package nextpinlocal is a deliberately isolated candidate pin shell.
// It uses existing atomic file/OS lock primitives, never the current
// app pin namespace. The caller explicitly supplies an existing local
// candidate directory and only an actual opaque verification receipt
// can commit a state. No repository/network/key access.
package nextpinlocal

import (
	"context"
	"errors"
	"io"
	"os"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/nexttrust"
	"github.com/enbu-net/enbu/pkg/clock"
	"github.com/enbu-net/enbu/pkg/fsutil"
)

const pinName = "next-candidate-pin.cbor"
const lockName = "next-candidate-pin.lock"
const maxPinBytes = 4096

type Store struct {
	root  *os.Root
	clock clock.Clock
}

var ErrNoCandidatePin = errors.New("candidate pin not initialized")
var ErrReadbackMismatch = errors.New("candidate pin atomic write readback differs")
var ErrPinFileBoundary = errors.New("candidate pin or lock is not its dedicated regular file")

// Open does not create the directory or a pin. This directory must be
// dedicated to candidate state; it is not the existing app directory.
func Open(directory string) (*Store, error) {
	if directory == "" {
		return nil, artifact.ErrInvalid
	}
	root, err := os.OpenRoot(directory)
	if err != nil {
		return nil, err
	}
	return &Store{root: root, clock: clock.New()}, nil
}
func (s *Store) Close() error { return s.root.Close() }
func (s *Store) Read(ctx context.Context) (*nexttrust.CandidatePinState, error) {
	lock, err := s.lock(ctx)
	if err != nil {
		return nil, err
	}
	defer func() { _ = lock.Close() }()
	return s.readLocked()
}
func (s *Store) lock(ctx context.Context) (*fsutil.Lock, error) {
	if err := s.regularLockName(); err != nil {
		return nil, err
	}
	lock, err := fsutil.LockFileContext(ctx, s.clock, s.root, lockName)
	if err != nil {
		return nil, err
	}
	if err := s.checkLock(lock); err != nil {
		_ = lock.Close()
		return nil, err
	}
	return lock, nil
}
func (s *Store) checkLock(lock *fsutil.Lock) error {
	ok, err := lock.MatchesRegularFile(s.root, lockName)
	if errors.Is(err, os.ErrNotExist) || err == nil && !ok {
		return ErrPinFileBoundary
	}
	return err
}
func (s *Store) regularLockName() error {
	info, err := s.root.Lstat(lockName)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return ErrPinFileBoundary
	}
	return nil
}
func (s *Store) readLocked() (*nexttrust.CandidatePinState, error) {
	raw, err := s.readRegular(pinName, maxPinBytes, ErrNoCandidatePin)
	if err != nil {
		return nil, err
	}
	return nexttrust.DecodeCandidatePinState(raw, maxPinBytes)
}
func (s *Store) readRegular(name string, limit int, missing error) ([]byte, error) {
	info, err := s.root.Lstat(name)
	if errors.Is(err, os.ErrNotExist) {
		return nil, missing
	}
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, ErrPinFileBoundary
	}
	f, err := s.root.Open(name)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	actual, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !actual.Mode().IsRegular() || !os.SameFile(info, actual) {
		return nil, ErrPinFileBoundary
	}
	raw, err := io.ReadAll(io.LimitReader(f, int64(limit)+1))
	if err != nil {
		return nil, err
	}
	if len(raw) > limit {
		return nil, artifact.ErrInvalid
	}
	return raw, nil
}
func (s *Store) Commit(ctx context.Context, receipt *nexttrust.CandidatePinReceipt, expected uint64) (*nexttrust.CandidatePinState, error) {
	return s.commit(ctx, receipt, expected, nil)
}
func (s *Store) commit(ctx context.Context, receipt *nexttrust.CandidatePinReceipt, expected uint64, beforeRename func() error) (*nexttrust.CandidatePinState, error) {
	lock, err := s.lock(ctx)
	if err != nil {
		return nil, err
	}
	defer func() { _ = lock.Close() }()
	if _, err := s.root.Lstat(issuanceName); err == nil {
		return nil, ErrCandidateIssuancePending
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	return s.commitLocked(ctx, lock, receipt, expected, beforeRename)
}
func (s *Store) commitLocked(ctx context.Context, lock *fsutil.Lock, receipt *nexttrust.CandidatePinReceipt, expected uint64, beforeRename func() error) (*nexttrust.CandidatePinState, error) {
	current, err := s.readLocked()
	if err != nil && !errors.Is(err, ErrNoCandidatePin) {
		return nil, err
	}
	next, changed, err := nexttrust.ApplyCandidatePin(current, receipt, expected)
	if err != nil {
		return nil, err
	}
	if !changed {
		return next, nil
	}
	raw, err := nexttrust.EncodeCandidatePinState(next, maxPinBytes)
	if err != nil {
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
	if err := fsutil.WriteFileAtomicRootWith(s.root, pinName, raw, 0o600, opts); err != nil {
		return nil, err
	}
	readback, err := s.readLocked()
	if err != nil {
		return nil, err
	}
	if readback == nil || *readback != *next {
		return nil, ErrReadbackMismatch
	}
	return readback, nil
}
