package nexttrust

import (
	"context"
	"slices"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
)

type candidateIncrementalMode uint8

const (
	candidateIncrementalData candidateIncrementalMode = iota
	candidateIncrementalIndex
	candidateIncrementalCarry
)

func candidateOpenIncremental(ctx context.Context, reader candidateObjectReader, initial *CandidateFixtureInput, prior *CandidatePinReceipt, b CandidateBoundedBudget, mode candidateIncrementalMode) (*candidateBoundedState, error) {
	if initial == nil || !prior.valid() || prior.bounded == nil || len(initial.Commits) != 0 || initial.Cut != nil || len(initial.MaterialReads) != 0 || (initial.PathMode != CandidateFixtureDirectPath && initial.PathMode != CandidateFixturePositionalIndexedPath) {
		return nil, artifact.ErrInvalid
	}
	if b.MaxCuts < 1 || b.MaxCuts > CandidateBoundedHistoryLimit || prior.value.Sequence > uint64(b.MaxCuts) || b.MaxHistoryBytes < 1 || b.MaxHistoryBytes > candidateBoundedHistoryMaxBytes {
		return nil, nextwire.ErrPayloadBudget
	}
	t, err := checkCandidateInitialTrust(ctx, reader, initial, b.Fixture)
	if err != nil {
		return nil, err
	}
	if err := candidateGenesisSingleOwner(ctx, reader, t, &initial.Root, b.Fixture); err != nil {
		return nil, err
	}
	gen := t.anchor
	v := CandidatePinValue{Workspace: gen.body.Workspace, Scope: gen.body.Scope, Device: t.device, Root: t.grant.root.ref, Grant: t.grant.ref, Anchor: gen.ref, Term: t.grant.body.Term}
	if !sameCandidatePinIdentity(&prior.value, &v) || gen.ref != prior.bounded.anchors[0] {
		return nil, ErrCandidatePinIdentity
	}
	scope, err := candidateOpenScope(ctx, reader, t, initial.Identity, b.Fixture)
	if err != nil {
		return nil, err
	}
	keep := false
	defer func() {
		if !keep {
			scope.close()
		}
	}()
	if err := candidateGenesisMembership(ctx, reader, scope, b.Fixture); err != nil {
		return nil, err
	}
	pinned, err := readCandidatePinnedAnchor(ctx, reader, scope, prior, b.Fixture)
	if err != nil {
		return nil, err
	}
	scope.trust.anchor = pinned
	snapshot, err := candidateSnapshot(ctx, reader, scope, pinned, &prior.cut.Snapshot, b.Fixture)
	if err != nil {
		return nil, err
	}
	if len(snapshot.candidates) != 1 || snapshot.candidates[0].Value == nil {
		return nil, ErrCandidateCoverageMismatch
	}
	s := &candidateBoundedState{scope: scope, snapshot: snapshot, anchors: slices.Clone(prior.bounded.anchors), latest: prior.cut.Snapshot, material: &candidateMaterialContext{reader: reader, budget: b.Fixture.Material}}
	if mode != candidateIncrementalData {
		if err := s.openIncrementalHistory(ctx, reader, prior, b, mode == candidateIncrementalCarry); err != nil {
			return nil, err
		}
	}
	keep = true
	return s, nil
}
func readCandidatePinnedAnchor(ctx context.Context, reader candidateObjectReader, s *candidateAuthenticatedScope, prior *CandidatePinReceipt, b CandidateFixtureBudget) (*AnchorProof, error) {
	t := s.trust
	wire, err := candidateRecord(ctx, reader, &prior.cut.Anchor, CandidateFixtureAnchorControl, b.MaxRecordBytes)
	if err != nil {
		return nil, err
	}
	pinned, err := CheckAnchor(t.grant, prior.value.Anchor, wire, t.cardWire, b.MaxRecordBytes)
	if err != nil {
		return nil, err
	}
	seq := prior.value.Sequence
	refs := prior.bounded.anchors
	if pinned.ref != prior.value.Anchor || pinned.body.Seq != seq ||
		pinned.body.Horizon == nil || *pinned.body.Horizon != refs[0] || pinned.body.Previous == nil || *pinned.body.Previous != refs[seq-1] ||
		!slices.Equal(pinned.body.Keys.Skips, candidateExpectedSkips(refs, seq)) || !candidateUnchangedKeys(t.anchor, pinned) || pinned.body.Deletions != nil {
		return nil, ErrLink
	}
	return pinned, nil
}
func (s *candidateBoundedState) openIncrementalHistory(ctx context.Context, reader candidateObjectReader, prior *CandidatePinReceipt, b CandidateBoundedBudget, carry bool) error {
	a := s.scope.trust.anchor
	fb := b.Fixture
	raw, err := candidateSecondHistoryPlain(ctx, reader, s.scope, a, &s.latest, a.body.History, nextwire.HistoryIndex, fb.Payload.MaxBytes, fb)
	if err != nil {
		return err
	}
	defer clear(raw)
	var index candidateFirstHistoryIndex
	if err := artifact.DecodeBounded(raw, &index, fb.Payload.MaxBytes); err != nil {
		return err
	}
	pages := prior.bounded.pages
	if len(index.Pages) != len(pages) {
		return ErrCandidateHistoryMismatch
	}
	s.history = make([]candidateBoundedHistory, len(pages))
	for i := range pages {
		p := &pages[i]
		if p.id != index.Pages[i] {
			return ErrCandidateHistoryMismatch
		}
		if p.size > b.MaxHistoryBytes-s.historyBytes {
			return nextwire.ErrPayloadBudget
		}
		h := &s.history[i]
		h.id, h.size = p.id, p.size
		s.historyBytes += p.size
		if carry {
			wire, err := reader.Get(ctx, &s.latest, p.id, min(fb.MaxPackBytes, p.size))
			if err != nil {
				return err
			}
			if len(wire) != p.size {
				return ErrCandidateHistoryMismatch
			}
			if _, err := checkExactPack(a, p.id, nextwire.HistoryPage, wire, p.size); err != nil {
				return err
			}
			h.wire = wire
		}
	}
	return nil
}
func (s *candidateBoundedState) readIncrementalCurrent(ctx context.Context) (*CandidateFixtureMaterialObservation, error) {
	return candidateReadCutMaterial(ctx, s.material, &candidateVerifiedCut{anchor: s.scope.trust.anchor, snapshot: s.snapshot}, &s.latest)
}
