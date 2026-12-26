package nextmemberlocal

import (
	"bytes"
	"context"
	"errors"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/nexttrust"
	"github.com/enbu-net/enbu/pkg/fsutil"
)

// PreparedOperation and RecoveryOperation obtain actual checked
// member intent through a separate composition shell. Store never
// acquires a key or interprets persisted data by itself.
type PreparedOperation func() (*nexttrust.VerifiedCandidateMemberPending, error)
type RecoveryOperation func([]byte) (*nexttrust.VerifiedCandidateMemberPending, error)
type PublishOperation func(*nexttrust.VerifiedCandidateMemberPending) (*nexttrust.VerifiedMemberPendingCompletion, error)

// RunNew holds the same dedicated lock from existing-pending check
// through exact stage/readback and actual independent completion.
// A cooperating competing Begin cannot sign a replacement while an
// earlier member publication is pending. Callbacks must not reenter
// this Store. Unknown publication or incomplete cleanup leaves
// exact signed bytes; no authority pin or remote operation here.
func (s *Store) RunNew(ctx context.Context, prepare PreparedOperation, publish PublishOperation) error {
	if s == nil || prepare == nil || publish == nil {
		return artifact.ErrInvalid
	}
	l, err := s.lock(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = l.Close() }()
	if _, err = s.readLocked(); err == nil {
		return ErrMemberPendingConflict
	} else if !errors.Is(err, ErrNoMemberPending) {
		return err
	}
	p, err := prepare()
	if err != nil {
		return err
	}
	raw, err := p.Wire()
	if err != nil {
		return err
	}
	if err = s.stageLocked(ctx, l, raw, nil, nil); err != nil {
		return err
	}
	return s.publishLocked(ctx, l, p, raw, publish)
}

// RunPending loads bounded untrusted bytes and invokes independent
// current own-member proof reconstruction. Recovered opaque intent
// must contain the exact original frame, not a new signing or root.
// No prepare/signer callback is accepted by this mode.
func (s *Store) RunPending(ctx context.Context, reconstruct RecoveryOperation, publish PublishOperation) error {
	if s == nil || reconstruct == nil || publish == nil {
		return artifact.ErrInvalid
	}
	l, err := s.lock(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = l.Close() }()
	raw, err := s.readLocked()
	if err != nil {
		return err
	}
	p, err := reconstruct(bytes.Clone(raw))
	if err != nil {
		return err
	}
	checked, err := p.Wire()
	if err != nil {
		return err
	}
	if !bytes.Equal(checked, raw) {
		return ErrMemberPendingConflict
	}
	return s.publishLocked(ctx, l, p, raw, publish)
}
func (s *Store) publishLocked(ctx context.Context, l *fsutil.Lock, p *nexttrust.VerifiedCandidateMemberPending, raw []byte, publish PublishOperation) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := s.checkLock(l); err != nil {
		return err
	}
	current, err := s.readLocked()
	if err != nil {
		return err
	}
	if !bytes.Equal(current, raw) {
		return ErrMemberPendingConflict
	}
	c, err := publish(p)
	if err != nil {
		return err
	}
	if !c.Matches(raw) {
		return ErrMemberPendingConflict
	}
	return s.completeLocked(ctx, l, c.Matches, nil, nil)
}
