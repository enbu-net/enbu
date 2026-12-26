package nextmemberlocal

import (
	"bytes"
	"context"
	"errors"
	"os"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/nexttrust"
)

// Completion marker is exactly the original signed compact intent
// moved to a distinct rooted basename; not a persisted completion proof.
// Actual cleanup and deleting Packs are deliberately absent.
func streamRegularPresence(root *os.Root, name string) (os.FileInfo, error) {
	info, err := root.Lstat(name)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, ErrStreamStageBoundary
	}
	return info, nil
}

func streamIntentMarkerFiles(root *os.Root) (os.FileInfo, os.FileInfo, error) {
	pending, err := streamRegularPresence(root, streamIntentName)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, nil, err
	}
	marker, err := streamRegularPresence(root, streamCleanupName)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, nil, err
	}
	if pending != nil && marker != nil {
		return nil, nil, ErrStreamStageConflict
	}
	return pending, marker, nil
}

// ReadCleanupWitness returns only untrusted raw original signed bytes;
// remote-only completion must be independently verified again.
func (s *StreamSession) ReadCleanupWitness(ctx context.Context) ([]byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.check(ctx); err != nil {
		return nil, err
	}
	_, marker, err := streamIntentMarkerFiles(s.root)
	if err != nil {
		return nil, err
	}
	if marker == nil {
		return nil, ErrNoStreamCleanupWitness
	}
	return readStreamRegular(s.root, streamCleanupName, s.budget.MaxIntentBytes)
}

type streamWitnessObservation struct {
	name string
	info os.FileInfo
	wire []byte
}

func (s *StreamSession) observeCompletion(ctx context.Context) (*streamWitnessObservation, error) {
	if err := s.check(ctx); err != nil {
		return nil, err
	}
	pending, marker, err := streamIntentMarkerFiles(s.root)
	if err != nil {
		return nil, err
	}
	name, info := streamIntentName, pending
	if marker != nil {
		name, info = streamCleanupName, marker
	}
	if info == nil {
		return nil, ErrNoStreamIntent
	}
	wire, err := readStreamRegular(s.root, name, s.budget.MaxIntentBytes)
	if err != nil {
		return nil, err
	}
	actual, err := s.root.Lstat(name)
	if err != nil {
		return nil, err
	}
	if !actual.Mode().IsRegular() || !os.SameFile(info, actual) || actual.Size() != info.Size() {
		return nil, ErrStreamStageBoundary
	}
	return &streamWitnessObservation{name: name, info: info, wire: wire}, nil
}

func (s *StreamSession) checkCompletionObservation(ctx context.Context, want *streamWitnessObservation, name string) error {
	got, err := s.observeCompletion(ctx)
	if err != nil {
		return err
	}
	if got.name != name || !os.SameFile(got.info, want.info) || !bytes.Equal(got.wire, want.wire) {
		return ErrStreamStageConflict
	}
	return nil
}

// StreamCompletionContext supplies only the actual read-only transport,
// independently established prior accepted own access and checked local
// budgets. No cached completion proof is accepted from a caller.
type StreamCompletionContext struct {
	Transport   nexttrust.CandidateOCITransport
	Prior       *nexttrust.CandidateDeltaFixtureReader
	Access      *nexttrust.CandidateScaleMemberWriterInput
	Creation    nexttrust.CandidateCreationBudget
	OCI         nexttrust.CandidateOCIBudget
	IntentLimit int
}

type streamCompletionCheck func(ctx context.Context, wire []byte) ([]nexttrust.CandidateStreamedMaterialDescriptor, error)

// MarkCompletionWitness performs a fresh actual remote-only validation
// inside the same rooted lock, then one atomic same-file rename after
// the opaque result matches exact pending bytes. No callback-provided
// old proof can authorize this transition. All required local Packs are
// rechecked and retained. A successful marker is not cleanup, authority
// state or durable remote availability. No new service/default routes.
func (s *StreamSession) MarkCompletionWitness(ctx context.Context, in *StreamCompletionContext) error {
	if in == nil || in.Transport == nil || in.Prior == nil || in.Access == nil || in.IntentLimit <= 0 || in.IntentLimit > nexttrust.MaxCandidateMemberPendingBytes {
		return artifact.ErrInvalid
	}
	bound := *in
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.markCompletionWitness(ctx, func(ctx context.Context, wire []byte) ([]nexttrust.CandidateStreamedMaterialDescriptor, error) {
		p, err := nexttrust.RecoverPublishedCandidateStreamedCompletion(ctx, bound.Transport, bound.Prior, bound.Access, wire, bound.Creation, bound.OCI, bound.IntentLimit)
		if err != nil {
			return nil, err
		}
		if !p.MatchesIntent(wire) {
			return nil, ErrStreamStageConflict
		}
		return p.MaterialDescriptors()
	}, nil, nil)
}

func (s *StreamSession) markCompletionWitness(ctx context.Context, verify streamCompletionCheck, before, after func() error) error {
	original, err := s.observeCompletion(ctx)
	if err != nil {
		return err
	}
	descs, err := verify(ctx, original.wire)
	if err != nil {
		return err
	}
	if err = s.checkRequired(ctx, descs); err != nil {
		return err
	}
	if err = s.checkCompletionObservation(ctx, original, original.name); err != nil {
		return err
	}
	if original.name == streamCleanupName {
		return nil
	}
	if before != nil {
		if err = before(); err != nil {
			return err
		}
	}
	if err = s.checkRequired(ctx, descs); err != nil {
		return err
	}
	// Recheck exact source, absent target and lock immediately before
	// the single rooted rename. No fallback overwrites another file.
	// As for the existing store, this is a cooperative lock guarantee,
	// not a claim against arbitrary non-cooperating OS races.
	if err = s.renameCompletionWitness(ctx, original); err != nil {
		return err
	}
	if after != nil {
		if err = after(); err != nil {
			return err
		}
	}
	// Best-effort same-directory sync, like existing rooted atomic
	// writer. An error after rename cannot undo it; no power-loss claim.
	if dir, err := s.root.Open("."); err == nil {
		_ = dir.Sync()
		_ = dir.Close()
	}
	if err = s.checkCompletionObservation(ctx, original, streamCleanupName); err != nil {
		return err
	}
	return s.checkRequired(ctx, descs)
}

func (s *StreamSession) renameCompletionWitness(ctx context.Context, original *streamWitnessObservation) error {
	if err := s.checkCompletionObservation(ctx, original, streamIntentName); err != nil {
		return err
	}
	if err := s.check(ctx); err != nil {
		return err
	}
	pending, marker, err := streamIntentMarkerFiles(s.root)
	if err != nil {
		return err
	}
	if pending == nil || marker != nil || !os.SameFile(original.info, pending) || pending.Size() != original.info.Size() {
		return ErrStreamStageConflict
	}
	return s.root.Rename(streamIntentName, streamCleanupName)
}
