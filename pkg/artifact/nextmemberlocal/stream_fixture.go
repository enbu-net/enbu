//go:build fixture

package nextmemberlocal

import (
	"bytes"
	"context"

	"github.com/enbu-net/enbu/pkg/artifact/nexttrust"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
)

// Mechanical fixture-only hooks. Never in product build; an actual
// signed intent must be independently recovered after OS child death.
func (s *StreamSession) PutMaterialCrashFixture(ctx context.Context, id nextwire.ObjectID, raw []byte, before, after func() error) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.putPack(ctx, id, raw, before, after)
}
func (s *StreamSession) StageStreamBytesCrashFixture(ctx context.Context, raw []byte, descs []nexttrust.CandidateStreamedMaterialDescriptor, before, after func() error) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.stageIntent(ctx, raw, descs, before, after)
}

// Mechanical fixture-only handoff for real OS death at the rename.
// Parent separately derives actual remote-only signed completion.
func (s *StreamSession) MarkStreamCompletionCrashFixture(ctx context.Context, wire []byte, descs []nexttrust.CandidateStreamedMaterialDescriptor, before, after func() error) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.markCompletionWitness(ctx, func(_ context.Context, actual []byte) ([]nexttrust.CandidateStreamedMaterialDescriptor, error) {
		if !bytes.Equal(wire, actual) {
			return nil, ErrStreamStageConflict
		}
		return descs, nil
	}, before, after)
}
