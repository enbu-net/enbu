package nexttrust

import (
	"context"
	"slices"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
	"github.com/enbu-net/enbu/pkg/secretmem"
)

// candidateBoundedPin is ONLY in an opaque live verification receipt.
// It holds public exact Anchor refs and opaque verified page IDs/sizes,
// no raw keys, decrypted Snapshot, metadata or persisted proof state.
type candidateBoundedPin struct {
	anchors []nextwire.RecordRef
	pages   []candidateBoundedPinPage
}
type candidateBoundedPinPage struct {
	id   nextwire.ObjectID
	size int
}

func (p *candidateBoundedPin) valid(r *CandidatePinReceipt) bool {
	n := len(p.pages)
	if n < 1 || n > CandidateBoundedHistoryLimit || r.value.Sequence != uint64(n) {
		return false
	}
	if r.cut.Anchor.Owner != r.value.Anchor || len(p.anchors) != n+1 || len(p.pages) != n ||
		p.anchors[n] != r.value.Anchor || p.anchors[n-1] != r.prior.Anchor {
		return false
	}
	remaining := candidateBoundedHistoryMaxBytes
	for i := range p.pages {
		page := &p.pages[i]
		if page.id == (nextwire.ObjectID{}) || page.size <= 0 || page.size > remaining {
			return false
		}
		remaining -= page.size
	}
	return true
}

// BoundedValue exposes only the public value of an actual live bounded
// receipt, never the private verified path or history index state.
func (r *CandidatePinReceipt) BoundedValue() (CandidatePinValue, error) {
	if !r.valid() || r.bounded == nil {
		return CandidatePinValue{}, artifact.ErrInvalid
	}
	return r.value, nil
}

// VerifyCandidateBoundedPin reconstructs a live receipt after a full
// retained-chain audit of actual local OCI. A persisted CandidatePinState
// is deliberately not this proof. Only the single-owner genesis and
// unchanged-key bounded candidate are supported; latest network head
// discovery, durable receipt authentication and cross-term remain open.
func VerifyCandidateBoundedPin(ctx context.Context, source *CandidateFixtureOCIReader, in *CandidateFixtureSequenceInput, b CandidateBoundedBudget) (*CandidatePinReceipt, error) {
	if source == nil || in == nil || len(in.Epochs) == 0 {
		return nil, artifact.ErrInvalid
	}
	return secretmem.Run(func() (*CandidatePinReceipt, error) {
		reader, err := source.candidateOperation()
		if err != nil {
			return nil, err
		}
		s, err := candidateOpenBoundedMode(ctx, reader, in, []uint64{uint64(len(in.Epochs))}, b, true)
		if err != nil {
			return nil, err
		}
		defer s.scope.close()
		return candidateMakeBoundedReceipt(s, &in.Epochs[len(in.Epochs)-1].Cut)
	})
}
func candidateMakeBoundedReceipt(s *candidateBoundedState, cut *CandidateFixtureCut) (*CandidatePinReceipt, error) {
	t := s.scope.trust
	a := t.anchor
	n := len(s.history)
	if n < 1 || len(s.anchors) != n+1 || a.body.Seq != uint64(n) || cut == nil || cut.Snapshot != s.latest {
		return nil, artifact.ErrInvalid
	}
	v := CandidatePinValue{Workspace: a.body.Workspace, Scope: a.body.Scope, Device: t.device, Root: t.grant.root.ref, Grant: t.grant.ref, Anchor: a.ref, Term: t.grant.body.Term, Sequence: a.body.Seq}
	prior := v
	prior.Anchor = s.anchors[n-1]
	prior.Sequence--
	proof := &candidateBoundedPin{anchors: slices.Clone(s.anchors), pages: make([]candidateBoundedPinPage, n)}
	for i := range s.history {
		proof.pages[i] = candidateBoundedPinPage{id: s.history[i].id, size: s.history[i].size}
	}
	r := &CandidatePinReceipt{proof: candidatePinSuccessor, value: v, prior: prior, cut: *cut, bounded: proof}
	if !r.valid() {
		return nil, artifact.ErrInvalid
	}
	return r, nil
}

// VerifyCandidateIncrementalPin consumes a real live bounded predecessor
// proof. It reopens actual exact current signed context, verifies the
// next Commit/projection/history, and checks latest root ownership and
// material. It does not replay previous accepted Commit roots. Full
// history ciphertext ownership still requires reading old carried pages
// in the new Snapshot, absent a verified provider retention contract.
func VerifyCandidateIncrementalPin(ctx context.Context, source *CandidateFixtureOCIReader, initial *CandidateFixtureInput, prior *CandidatePinReceipt, update *CandidateFixtureLocator, cut *CandidateFixtureCut, b CandidateBoundedBudget) (*CandidatePinReceipt, error) {
	if source == nil || update == nil || cut == nil {
		return nil, artifact.ErrInvalid
	}
	return secretmem.Run(func() (*CandidatePinReceipt, error) {
		reader, err := source.candidateOperation()
		if err != nil {
			return nil, err
		}
		s, err := candidateCheckIncrementalSuccessor(ctx, reader, initial, prior, update, cut, b)
		if err != nil {
			return nil, err
		}
		defer s.scope.close()
		return candidateMakeBoundedReceipt(s, cut)
	})
}

// Shared actual successor verification, but only the concrete OCI
// receipt entry point above turns this private state into a pin proof.
func candidateCheckIncrementalSuccessor(ctx context.Context, reader candidateObjectReader, initial *CandidateFixtureInput, prior *CandidatePinReceipt, update *CandidateFixtureLocator, cut *CandidateFixtureCut, b CandidateBoundedBudget) (*candidateBoundedState, error) {
	if update == nil || cut == nil {
		return nil, artifact.ErrInvalid
	}
	s, err := candidateOpenIncremental(ctx, reader, initial, prior, b, candidateIncrementalIndex)
	if err != nil {
		return nil, err
	}
	keep := false
	defer func() {
		if !keep {
			s.scope.close()
		}
	}()
	if err := s.step(ctx, reader, update, cut, true, b); err != nil {
		return nil, err
	}
	if err := s.checkFinalHistoryOwnership(ctx, reader, b.Fixture); err != nil {
		return nil, err
	}
	keep = true
	return s, nil
}

// ReadCandidatePinnedCurrent reads one exact full material value under a
// live bounded receipt. No history pages/indices or prior Commit roots,
// global discovery, new head assertion, pin movement or write.
func ReadCandidatePinnedCurrent(ctx context.Context, source *CandidateFixtureOCIReader, initial *CandidateFixtureInput, prior *CandidatePinReceipt, b CandidateBoundedBudget) (*CandidateFixtureMaterialObservation, error) {
	if source == nil {
		return nil, artifact.ErrInvalid
	}
	return secretmem.Run(func() (*CandidateFixtureMaterialObservation, error) {
		reader, err := source.candidateOperation()
		if err != nil {
			return nil, err
		}
		s, err := candidateOpenIncremental(ctx, reader, initial, prior, b, candidateIncrementalData)
		if err != nil {
			return nil, err
		}
		defer s.scope.close()
		return s.readIncrementalCurrent(ctx)
	})
}
