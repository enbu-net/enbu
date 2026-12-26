package nextmemberlocal

import (
	"bytes"
	"context"
	"errors"
	"math"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/nexttrust"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
)

// ReadIntent yields bounded untrusted raw bytes only. Recovery must
// reconstruct actual signerless proof via nexttrust, never trust this.
func (s *StreamSession) ReadIntent(ctx context.Context) ([]byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.check(ctx); err != nil {
		return nil, err
	}
	return s.readIntent()
}
func (s *StreamSession) readIntent() ([]byte, error) {
	pending, marker, err := streamIntentMarkerFiles(s.root)
	if err != nil {
		return nil, err
	}
	if marker != nil {
		return nil, ErrStreamCleanupWitness
	}
	if pending == nil {
		return nil, ErrNoStreamIntent
	}
	return readStreamRegular(s.root, streamIntentName, s.budget.MaxIntentBytes)
}

// StageIntent accepts only an actual verified signed member intent,
// checks every required persisted Pack exact SHA256+size, then commits
// compact bytes atomically under the same cooperative lock.
func (s *StreamSession) StageIntent(ctx context.Context, p *nexttrust.VerifiedCandidateStreamedIntent) error {
	raw, err := p.Wire()
	if err != nil {
		return err
	}
	descriptors, err := p.MaterialDescriptors()
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.stageIntent(ctx, raw, descriptors, nil, nil)
}
func (s *StreamSession) checkRequired(ctx context.Context, descs []nexttrust.CandidateStreamedMaterialDescriptor) error {
	if len(descs) > s.budget.MaxPacks {
		return ErrStreamStageBudget
	}
	seen := make(map[nextwire.ObjectID]bool, len(descs))
	for _, d := range descs {
		if err := s.check(ctx); err != nil {
			return err
		}
		if d.Object == (nextwire.ObjectID{}) || seen[d.Object] || d.WireBytes == 0 || d.WireBytes > math.MaxInt {
			return artifact.ErrInvalid
		}
		seen[d.Object] = true
		size := int(d.WireBytes)
		if size > s.budget.MaxPackBytes {
			return artifact.ErrInvalid
		}
		raw, err := s.readPack(d.Object, size)
		if err != nil {
			return err
		}
		if uint64(len(raw)) != d.WireBytes {
			return ErrStreamStageConflict
		}
	}
	return nil
}
func (s *StreamSession) stageIntent(ctx context.Context, raw []byte, descs []nexttrust.CandidateStreamedMaterialDescriptor, before, after func() error) error {
	if err := s.check(ctx); err != nil {
		return err
	}
	if len(raw) == 0 || len(raw) > s.budget.MaxIntentBytes {
		return ErrStreamStageBudget
	}
	existing, err := s.readIntent()
	if err == nil {
		if !bytes.Equal(existing, raw) {
			return ErrStreamStageConflict
		}
		return s.checkRequired(ctx, descs)
	}
	if !errors.Is(err, ErrNoStreamIntent) {
		return err
	}
	usage, err := scanStreamStorage(s.root, s.budget)
	if err != nil {
		return err
	}
	if uint64(len(raw)) > s.budget.MaxStorageBytes-usage.bytes {
		return ErrStreamStageBudget
	}
	if err = s.checkRequired(ctx, descs); err != nil {
		return err
	}
	pre := func() error {
		if before != nil {
			if err := before(); err != nil {
				return err
			}
		}
		if err := s.noPending(); err != nil {
			return err
		}
		return s.checkRequired(ctx, descs)
	}
	if err = s.writeNew(ctx, streamIntentName, raw, pre, after); err != nil {
		return err
	}
	current, err := s.readIntent()
	if err != nil {
		return err
	}
	if !bytes.Equal(current, raw) {
		return ErrStreamStageConflict
	}
	if err = s.checkRequired(ctx, descs); err != nil {
		return err
	}
	return nil
}
