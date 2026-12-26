// Package nextmemberlocal is a separate candidate-only local member
// pending shell. It never opens the authority pin or v1–5 issuance
// namespace, has no network or keys, and treats loaded bytes as
// untrusted until actual independent member proof is reconstructed.
package nextmemberlocal

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/nexttrust"
	"github.com/enbu-net/enbu/pkg/clock"
	"github.com/enbu-net/enbu/pkg/fsutil"
)

const pendingName = "next-candidate-member-pending.cbor"
const lockName = "next-candidate-member-pending.lock"

var ErrNoMemberPending = errors.New("no candidate member publication pending")
var ErrMemberPendingConflict = errors.New("different exact member publication already pending")
var ErrMemberPendingBoundary = errors.New("candidate member pending file or lock must be a dedicated regular file")
var ErrMemberPendingReadback = errors.New("candidate member pending atomic readback differs")

type Store struct {
	root  *os.Root
	clock clock.Clock
}

// Open requires an existing dedicated directory, never creates a pin,
// authority outbox, or application state directory.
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

func (s *Store) lock(ctx context.Context) (*fsutil.Lock, error) {
	info, err := s.root.Lstat(lockName)
	if err == nil && !info.Mode().IsRegular() {
		return nil, ErrMemberPendingBoundary
	}
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	l, err := fsutil.LockFileContext(ctx, s.clock, s.root, lockName)
	if err != nil {
		return nil, err
	}
	if err = s.checkLock(l); err != nil {
		_ = l.Close()
		return nil, err
	}
	return l, nil
}
func (s *Store) checkLock(l *fsutil.Lock) error {
	ok, err := l.MatchesRegularFile(s.root, lockName)
	if errors.Is(err, os.ErrNotExist) || err == nil && !ok {
		return ErrMemberPendingBoundary
	}
	return err
}

func (s *Store) readLocked() ([]byte, error) {
	info, err := s.root.Lstat(pendingName)
	if errors.Is(err, os.ErrNotExist) {
		return nil, ErrNoMemberPending
	}
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, ErrMemberPendingBoundary
	}
	f, err := s.root.Open(pendingName)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	actual, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !actual.Mode().IsRegular() || !os.SameFile(info, actual) {
		return nil, ErrMemberPendingBoundary
	}
	raw, err := io.ReadAll(io.LimitReader(f, nexttrust.MaxCandidateMemberPendingBytes+1))
	if err != nil {
		return nil, err
	}
	if len(raw) == 0 || len(raw) > nexttrust.MaxCandidateMemberPendingBytes {
		return nil, artifact.ErrInvalid
	}
	return raw, nil
}

// Read yields bounded untrusted bytes only. It cannot produce a
// prepared Commit, role proof or authorization for publication.
func (s *Store) Read(ctx context.Context) ([]byte, error) {
	l, err := s.lock(ctx)
	if err != nil {
		return nil, err
	}
	defer func() { _ = l.Close() }()
	return s.readLocked()
}

// Stage only accepts an actual verified member-local intent. Exact
// existing bytes are idempotent; a different intent conflicts. An
// independently accepted current position is required by construction
// of the opaque signed intent, not asserted by this local file store.
func (s *Store) Stage(ctx context.Context, p *nexttrust.VerifiedCandidateMemberPending) error {
	raw, err := p.Wire()
	if err != nil {
		return err
	}
	return s.stage(ctx, raw, nil, nil)
}
func (s *Store) stage(ctx context.Context, raw []byte, beforeReplace, afterReplace func() error) error {
	if len(raw) == 0 || len(raw) > nexttrust.MaxCandidateMemberPendingBytes {
		return artifact.ErrInvalid
	}
	l, err := s.lock(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = l.Close() }()
	return s.stageLocked(ctx, l, raw, beforeReplace, afterReplace)
}
func (s *Store) stageLocked(ctx context.Context, l *fsutil.Lock, raw []byte, beforeReplace, afterReplace func() error) error {
	if len(raw) == 0 || len(raw) > nexttrust.MaxCandidateMemberPendingBytes {
		return artifact.ErrInvalid
	}
	old, err := s.readLocked()
	if err == nil {
		if !bytes.Equal(raw, old) {
			return ErrMemberPendingConflict
		}
		return nil
	}
	if !errors.Is(err, ErrNoMemberPending) {
		return err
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
		if err := s.checkLock(l); err != nil {
			return err
		}
		if _, err := s.root.Lstat(pendingName); err == nil {
			return ErrMemberPendingConflict
		} else if !errors.Is(err, os.ErrNotExist) {
			return err
		}
		return nil
	}}
	if err = fsutil.WriteFileAtomicRootWith(s.root, pendingName, raw, 0o600, opts); err != nil {
		return err
	}
	if afterReplace != nil {
		if err = afterReplace(); err != nil {
			return err
		}
	}
	readback, err := s.readLocked()
	if err != nil {
		return err
	}
	if !bytes.Equal(raw, readback) {
		return ErrMemberPendingReadback
	}
	return nil
}

// Complete accepts only an independently observed actual exact
// published member root bound to the same exact raw signed intent.
// Invalid, unknown or absent pending is not a cleanup authorization.
// Neither an authority pin nor an alternative member Commit moves.
func (s *Store) Complete(ctx context.Context, p *nexttrust.VerifiedMemberPendingCompletion) error {
	return s.complete(ctx, p.Matches, nil, nil)
}
func (s *Store) complete(ctx context.Context, matches func([]byte) bool, beforeRemove, afterRemove func() error) error {
	l, err := s.lock(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = l.Close() }()
	return s.completeLocked(ctx, l, matches, beforeRemove, afterRemove)
}
func (s *Store) completeLocked(ctx context.Context, l *fsutil.Lock, matches func([]byte) bool, beforeRemove, afterRemove func() error) error {
	raw, err := s.readLocked()
	if err != nil {
		return err
	}
	if !matches(raw) {
		return ErrMemberPendingConflict
	}
	if beforeRemove != nil {
		if err = beforeRemove(); err != nil {
			return err
		}
	}
	if err = ctx.Err(); err != nil {
		return err
	}
	if err = s.checkLock(l); err != nil {
		return err
	}
	current, err := s.readLocked()
	if err != nil {
		return err
	}
	if !bytes.Equal(raw, current) || !matches(current) {
		return ErrMemberPendingConflict
	}
	if err = s.root.Remove(pendingName); err != nil {
		return err
	}
	if afterRemove != nil {
		if err = afterRemove(); err != nil {
			return err
		}
	}
	// Best-effort directory sync, same platform caveat as existing
	// rooted atomic primitives. No power-loss/whole-state rollback claim.
	if d, err := s.root.Open("."); err == nil {
		_ = d.Sync()
		_ = d.Close()
	}
	return nil
}
