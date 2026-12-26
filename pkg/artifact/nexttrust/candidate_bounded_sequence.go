package nexttrust

import (
	"context"
	"math/bits"
	"slices"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
	"github.com/enbu-net/enbu/pkg/secretmem"
)

// CandidateBoundedHistoryLimit is a local full-history fixture limit,
// not the product lifetime, commit, membership or retention limit.
// This slice never prunes its exact genesis horizon.
const CandidateBoundedHistoryLimit = 64
const candidateBoundedHistoryMaxBytes = 8 << 20

type CandidateBoundedBudget struct {
	Fixture                  CandidateFixtureBudget
	MaxCuts, MaxHistoryBytes int
}
type CandidateHistoryOperation uint8

const CandidateHistorySet CandidateHistoryOperation = 1

// CandidateVerifiedHistoryEntry is a typed candidate display observation,
// not an acceptance, timestamp or pruning proof.
type CandidateVerifiedHistoryEntry struct {
	Under          nextwire.RecordRef
	Term, Sequence uint64
	Commit         nextwire.StatementID
	Author         nextwire.DeviceID
	Artifact       nextwire.ArtifactID
	Operation      CandidateHistoryOperation
}
type CandidateBoundedObservation struct {
	Anchor         nextwire.RecordRef
	SnapshotDigest nextwire.SnapshotDigest
	History        []CandidateVerifiedHistoryEntry
	Material       []CandidateFixtureMaterialObservation
}
type candidateBoundedState struct {
	scope         *candidateAuthenticatedScope
	snapshot      *candidateAuthenticatedSnapshot
	anchors       []nextwire.RecordRef
	history       []candidateBoundedHistory
	latest        CandidateFixtureLocator
	historyBytes  int
	material      *candidateMaterialContext
	materialReads []CandidateFixtureMaterialObservation
}
type candidateBoundedHistory struct {
	id    nextwire.ObjectID
	wire  []byte
	size  int
	entry CandidateVerifiedHistoryEntry
}

// CheckCandidateBoundedSequence verifies an explicit retained contiguous
// genesis-to-current sequence in one bounded actual read operation, with
// one direct creation then one exact compare-version update per nonempty
// Cut. materialAt selects sorted distinct 1-based Cut positions for full
// material verification; unselected historical bytes are not claimed
// available. Current history independently owns every referenced page.
// No retained key changes, pruning, data mutation or pin movement.
func CheckCandidateBoundedSequence(ctx context.Context, source candidateFixtureSource, in *CandidateFixtureSequenceInput, materialAt []uint64, b CandidateBoundedBudget) (*CandidateBoundedObservation, error) {
	if source == nil || in == nil {
		return nil, artifact.ErrInvalid
	}
	return secretmem.Run(func() (*CandidateBoundedObservation, error) {
		reader, err := source.candidateOperation()
		if err != nil {
			return nil, err
		}
		s, err := candidateOpenBounded(ctx, reader, in, materialAt, b)
		if err != nil {
			return nil, err
		}
		defer s.scope.close()
		return s.observation(), nil
	})
}
func checkCandidateBoundedBudget(in *CandidateFixtureSequenceInput, materialAt []uint64, b CandidateBoundedBudget) error {
	if in == nil || len(in.Initial.Commits) != 0 || in.Initial.Cut != nil || len(in.Initial.MaterialReads) != 0 || in.Initial.PathMode > CandidateFixturePositionalIndexedPath {
		return artifact.ErrInvalid
	}
	if b.MaxCuts < 1 || b.MaxCuts > CandidateBoundedHistoryLimit || len(in.Epochs) == 0 || len(in.Epochs) > b.MaxCuts ||
		b.MaxHistoryBytes < 1 || b.MaxHistoryBytes > candidateBoundedHistoryMaxBytes || len(materialAt) > b.Fixture.Material.MaxRequests {
		return nextwire.ErrPayloadBudget
	}
	var prev uint64
	for _, seq := range materialAt {
		if seq <= prev || seq > uint64(len(in.Epochs)) {
			return artifact.ErrInvalid
		}
		prev = seq
	}
	return nil
}
func candidateOpenBounded(ctx context.Context, reader candidateObjectReader, in *CandidateFixtureSequenceInput, materialAt []uint64, b CandidateBoundedBudget) (*candidateBoundedState, error) {
	return candidateOpenBoundedMode(ctx, reader, in, materialAt, b, false)
}
func candidateOpenBoundedMode(ctx context.Context, reader candidateObjectReader, in *CandidateFixtureSequenceInput, materialAt []uint64, b CandidateBoundedBudget, owner bool) (*candidateBoundedState, error) {
	if err := checkCandidateBoundedBudget(in, materialAt, b); err != nil {
		return nil, err
	}
	initial, err := candidateStartSequence(ctx, reader, in, b.Fixture)
	if err != nil {
		return nil, err
	}
	keep := false
	defer func() {
		if !keep {
			initial.scope.close()
		}
	}()
	if owner {
		if err := candidateGenesisSingleOwner(ctx, reader, initial.scope.trust, &in.Initial.Root, b.Fixture); err != nil {
			return nil, err
		}
		if err := candidateGenesisMembership(ctx, reader, initial.scope, b.Fixture); err != nil {
			return nil, err
		}
	}
	if len(initial.snapshot.candidates) != 0 {
		return nil, ErrHandoverUnsupported
	}
	if err := candidateGenesisHistory(ctx, reader, initial.scope, &in.Initial.Snapshot, b.Fixture); err != nil {
		return nil, err
	}
	state := &candidateBoundedState{scope: initial.scope, snapshot: initial.snapshot, anchors: []nextwire.RecordRef{initial.scope.trust.anchor.ref}, material: &candidateMaterialContext{reader: reader, budget: b.Fixture.Material}}
	selected := 0
	for i := range in.Epochs {
		epoch := &in.Epochs[i]
		if len(epoch.Commits) != 1 || len(epoch.Queries) != 0 {
			return nil, ErrHandoverUnsupported
		}
		seq := uint64(i + 1)
		read := selected < len(materialAt) && materialAt[selected] == seq
		if err := state.step(ctx, reader, &epoch.Commits[0], &epoch.Cut, read, b); err != nil {
			return nil, err
		}
		if read {
			selected++
		}
	}
	if err := state.checkFinalHistoryOwnership(ctx, reader, b.Fixture); err != nil {
		return nil, err
	}
	keep = true
	return state, nil
}
func (s *candidateBoundedState) observation() *CandidateBoundedObservation {
	out := &CandidateBoundedObservation{Anchor: s.scope.trust.anchor.ref, SnapshotDigest: s.scope.trust.anchor.body.SnapshotDigest, History: make([]CandidateVerifiedHistoryEntry, len(s.history)), Material: slices.Clone(s.materialReads)}
	for i := range s.history {
		out.History[i] = s.history[i].entry
	}
	return out
}
func (s *candidateBoundedState) direct(ctx context.Context, reader candidateObjectReader, loc *CandidateFixtureLocator, b CandidateFixtureBudget) (*replayRecord, *replayCoreResult, error) {
	if err := ctx.Err(); err != nil {
		return nil, nil, err
	}
	if b.Replay.MaxCommits < 1 {
		return nil, nil, nextwire.ErrPayloadBudget
	}
	got, err := candidateCommit(ctx, reader, s.scope, loc, b)
	if err != nil {
		return nil, nil, err
	}
	r := &got.record
	if len(r.changes.Edits) != 1 || r.changes.Origin != nil {
		return nil, nil, ErrHandoverUnsupported
	}
	edit := &r.changes.Edits[0]
	if !candidateBoundedDirectEdit(s.snapshot, edit) {
		return nil, nil, ErrCandidateCoverageMismatch
	}
	core, err := replayEpochCore(s.scope.trust.anchor, s.snapshot.candidates, []*replayRecord{r}, b.Replay)
	if err != nil {
		return nil, nil, err
	}
	if len(core.applied) != 1 || core.applied[0] != r.ref.Statement || len(core.live) != 1 || core.live[0].Value == nil ||
		core.live[0].Version != (nextwire.VersionID{Artifact: edit.Artifact, Commit: r.ref.Statement}) {
		return nil, nil, ErrCandidateCoverageMismatch
	}
	return r, core, nil
}
func candidateBoundedDirectEdit(s *candidateAuthenticatedSnapshot, e *nextwire.Edit) bool {
	if e.Value == nil || e.Base != nil {
		return false
	}
	if len(s.candidates) == 0 {
		return e.Create != nil && len(e.Observed) == 0
	}
	if len(s.candidates) != 1 || s.candidates[0].Value == nil || e.Create != nil || len(e.Observed) != 1 {
		return false
	}
	v := s.candidates[0].Version
	return e.Artifact == v.Artifact && e.Observed[0] == v
}
func (s *candidateBoundedState) expectedSkips(seq uint64) []nextwire.RecordRef {
	return candidateExpectedSkips(s.anchors, seq)
}
func candidateExpectedSkips(anchors []nextwire.RecordRef, seq uint64) []nextwire.RecordRef {
	out := make([]nextwire.RecordRef, 0, bits.Len64(seq))
	for d := uint64(1); d <= seq; d <<= 1 {
		out = append(out, anchors[seq-d])
	}
	return out
}

func (s *candidateBoundedState) step(ctx context.Context, reader candidateObjectReader, commit *CandidateFixtureLocator, loc *CandidateFixtureCut, read bool, b CandidateBoundedBudget) error {
	if len(s.history) >= b.MaxCuts {
		return nextwire.ErrPayloadBudget
	}
	r, core, err := s.direct(ctx, reader, commit, b.Fixture)
	if err != nil {
		return err
	}
	cut, err := candidateReadSuccessor(ctx, reader, s.scope, &loc.Anchor, b.Fixture)
	if err != nil {
		return err
	}
	seq := uint64(len(s.anchors))
	if cut.body.Seq != seq || cut.body.Horizon == nil || *cut.body.Horizon != s.anchors[0] || !slices.Equal(cut.body.Keys.Skips, s.expectedSkips(seq)) {
		return ErrLink
	}
	checked, err := candidateVerifyProjection(ctx, reader, s.scope, core, cut, loc, b.Fixture)
	if err != nil {
		return err
	}
	page, err := s.readBoundedHistory(ctx, reader, r, cut, &loc.Snapshot, b)
	if err != nil {
		return err
	}
	if read {
		// Shared checked aggregate material request/chunk/byte budget.
		s.material.reader = reader
		got, err := candidateReadCutMaterial(ctx, s.material, checked, &loc.Snapshot)
		if err != nil {
			return err
		}
		s.materialReads = append(s.materialReads, *got)
	}
	s.scope.trust.anchor = cut
	s.snapshot = checked.snapshot
	s.anchors = append(s.anchors, cut.ref)
	s.history = append(s.history, *page)
	s.historyBytes += page.size
	s.latest = loc.Snapshot
	return nil
}
