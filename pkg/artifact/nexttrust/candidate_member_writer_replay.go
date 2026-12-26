package nexttrust

import (
	"context"

	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
)

type candidateMemberWriterReplay struct {
	snapshot     *candidateAuthenticatedSnapshot
	records      []*replayRecord
	core         *replayCoreResult
	roots        map[nextwire.StatementID]CandidateFixtureLocator
	snapshotRoot CandidateFixtureLocator
}

func (w *candidateMemberWriterReplay) close() {
	if w.snapshot != nil {
		for i := range w.snapshot.candidates {
			v := &w.snapshot.candidates[i]
			candidateClearMemberValue(v.Value)
			if v.Previous != nil {
				candidateClearMemberValue(&v.Previous.Value)
			}
		}
	}
	for _, r := range w.records {
		if r != nil && r.changes != nil {
			candidateClearMemberEdits(r.changes.Edits)
		}
	}
}
func candidateClearMemberValue(v *nextwire.ArtifactValue) {
	if v == nil {
		return
	}
	clear(v.Material.Inline)
	if v.Material.Blob != nil {
		clear(v.Material.Blob.DEK)
	}
}
func candidateClearMemberEdits(edits []nextwire.Edit) {
	for i := range edits {
		candidateClearMemberValue(edits[i].Value)
	}
}
func candidateOpenMemberWriterReplay(ctx context.Context, reader candidateObjectReader, scope *candidateAuthenticatedScope, snapshotRoot *CandidateFixtureLocator, selected []CandidateFixtureLocator, b CandidateFixtureBudget) (*candidateMemberWriterReplay, error) {
	w := &candidateMemberWriterReplay{snapshotRoot: *snapshotRoot}
	keep := false
	defer func() {
		if !keep {
			w.close()
		}
	}()
	var err error
	w.snapshot, err = candidateSnapshot(ctx, reader, scope, scope.trust.anchor, &w.snapshotRoot, b)
	if err != nil {
		return nil, err
	}
	for i := range w.snapshot.candidates {
		v := &w.snapshot.candidates[i]
		if v.Previous != nil || v.Value != nil && v.Value.Metadata.Merge != nextwire.MergeOpaque {
			return nil, ErrHandoverUnsupported
		}
	}
	w.records, err = candidateCommitRecords(ctx, reader, scope, selected, b)
	if err != nil {
		return nil, err
	}
	if err = candidateOrdinaryOpaqueRecords(w.records); err != nil {
		return nil, err
	}
	for _, r := range w.records {
		for i := range r.changes.Edits {
			if r.changes.Edits[i].Base != nil {
				return nil, ErrHandoverUnsupported
			}
		}
	}
	w.core, err = replayEpochCore(scope.trust.anchor, w.snapshot.candidates, w.records, b.Replay)
	if err != nil {
		return nil, err
	}
	if len(w.core.applied) != len(w.records) {
		return nil, ErrCandidateCoverageMismatch
	}
	w.roots, err = candidateMembershipCommitRoots(w.records, selected)
	if err != nil {
		return nil, err
	}
	keep = true
	return w, nil
}

// The new whole Commit must fit the same replay budget as the
// supplied current roots plus accepted Snapshot; use actual worklist
// allowance, not a second approximation of dependency accounting.
func candidateMemberWriterReplayAllowance(core *replayCoreResult, edits []CandidateMemberEdit) error {
	if len(edits) > core.remainingVersions {
		return nextwire.ErrPayloadBudget
	}
	deps := core.remainingDeps
	for i := range edits {
		if len(edits[i].Observed) > deps {
			return nextwire.ErrPayloadBudget
		}
		deps -= len(edits[i].Observed)
	}
	return nil
}

func candidateMemberSingleBase(core *replayCoreResult, e *CandidateMemberEdit) (*nextwire.SnapshotCandidate, error) {
	var match *nextwire.SnapshotCandidate
	for i := range core.live {
		v := &core.live[i]
		if v.Version.Artifact != e.Artifact {
			continue
		}
		if match != nil {
			return nil, ErrCandidateMemberWriterBase
		}
		match = v
	}
	if match == nil || match.Value == nil || match.Version != e.Observed[0] {
		return nil, ErrCandidateMemberWriterBase
	}
	return match, nil
}
func candidateCheckMemberWriterBases(ctx context.Context, reader candidateObjectReader, scope *candidateAuthenticatedScope, w *candidateMemberWriterReplay, edits []CandidateMemberEdit, b CandidateFixtureMaterialBudget) error {
	return candidateCheckMemberWriterBasesWithContext(ctx, scope, w, edits, &candidateMaterialContext{reader: reader, budget: b})
}

func candidateCheckMemberWriterBasesWithContext(ctx context.Context, scope *candidateAuthenticatedScope, w *candidateMemberWriterReplay, edits []CandidateMemberEdit, material *candidateMaterialContext) error {
	for i := range edits {
		e := &edits[i]
		if e.Kind == CandidateMemberCreate {
			continue
		}
		v, err := candidateMemberSingleBase(w.core, e)
		if err != nil {
			return err
		}
		if material.budget.MaxRequests < 1 {
			return nextwire.ErrPayloadBudget
		}
		material.budget.MaxRequests--
		loc := w.snapshotRoot
		sourceKind := CandidateMaterialSuccessorRoot
		if root, ok := w.roots[v.Version.Commit]; ok {
			loc = root
			sourceKind = CandidateMaterialReplayRoot
		}
		_, err = material.readSelected(ctx, &CandidateFixtureMaterialRequest{Version: v.Version, Mode: CandidateMaterialFull, Source: sourceKind}, &candidateMaterialSource{value: v.Value, anchor: scope.trust.anchor, locator: &loc})
		if err != nil {
			return err
		}
	}
	return nil
}
