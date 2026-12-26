package nexttrust

import (
	"context"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
	"github.com/enbu-net/enbu/pkg/secretmem"
)

type CandidateFixtureSequenceInput struct {
	// Initial is an exact first Anchor and Snapshot, before any replay.
	// Material reads and optional one-shot Cut are outside this sequence.
	Initial         CandidateFixtureInput
	InitialCoverage CandidateFixtureLocator
	Epochs          []CandidateFixtureEpoch
}
type CandidateFixtureEpoch struct {
	Commits []CandidateFixtureLocator
	Cut     CandidateFixtureCut
	Queries []CandidateFixtureLateQuery
}
type CandidateFixtureLateQuery struct {
	MadeUnder nextwire.RecordRef
	Statement nextwire.StatementID
}
type CandidateFixtureLateState uint8

const (
	CandidateLateUnknown CandidateFixtureLateState = iota
	CandidateLateCurrent
	CandidateLateListed
	CandidateLateNotListed
)

type CandidateFixtureLateObservation struct {
	Query CandidateFixtureLateQuery
	State CandidateFixtureLateState
}
type CandidateFixtureSequenceBudget struct {
	Fixture                                                      CandidateFixtureBudget
	MaxCuts, MaxRetainedAnchors, MaxRetainedReceipts, MaxQueries int
}
type CandidateFixtureSequenceResult struct {
	Cuts                                      []CandidateFixtureCutObservation
	PeakRetainedAnchors, PeakRetainedReceipts int
}
type CandidateFixtureCutObservation struct {
	Sequence                                   uint64
	Anchor                                     nextwire.RecordRef
	SnapshotDigest                             nextwire.SnapshotDigest
	Applied, RetainedAnchors, RetainedReceipts int
	Late                                       []CandidateFixtureLateObservation
}
type candidateSequenceState struct {
	scope    *candidateAuthenticatedScope
	snapshot *candidateAuthenticatedSnapshot
	entries  []candidateSequenceEntry // contiguous authenticated retained suffix
}
type candidateSequenceEntry struct {
	anchor  *AnchorProof
	covered []nextwire.StatementID
}

// RunCandidateFixtureSequence verifies actual same-term unchanged-key
// cut-to-cut projections using one fresh read operation per epoch.
// It retains only a bounded authenticated suffix in memory, never
// persists a pin, deletes objects, imports late edits or changes keys.
func RunCandidateFixtureSequence(ctx context.Context, source candidateFixtureSource, in *CandidateFixtureSequenceInput, b *CandidateFixtureSequenceBudget) (*CandidateFixtureSequenceResult, error) {
	return secretmem.Run(func() (*CandidateFixtureSequenceResult, error) {
		return runCandidateFixtureSequence(ctx, source, in, b)
	})
}
func runCandidateFixtureSequence(ctx context.Context, source candidateFixtureSource, in *CandidateFixtureSequenceInput, b *CandidateFixtureSequenceBudget) (*CandidateFixtureSequenceResult, error) {
	if source == nil || in == nil || b == nil || len(in.Initial.Commits) != 0 || in.Initial.Cut != nil || len(in.Initial.MaterialReads) != 0 || in.Initial.PathMode > CandidateFixturePositionalIndexedPath {
		return nil, artifact.ErrInvalid
	}
	if len(in.Epochs) > b.MaxCuts || b.MaxRetainedAnchors < 1 || b.MaxRetainedReceipts < 0 || b.MaxQueries < 0 {
		return nil, nextwire.ErrPayloadBudget
	}
	initReader, err := source.candidateOperation()
	if err != nil {
		return nil, err
	}
	state, err := candidateStartSequence(ctx, initReader, in, b.Fixture)
	if err != nil {
		return nil, err
	}
	defer state.scope.close()
	out := &CandidateFixtureSequenceResult{Cuts: make([]CandidateFixtureCutObservation, 0, len(in.Epochs)), PeakRetainedAnchors: 1}
	remainingQueries := b.MaxQueries
	for i := range in.Epochs {
		epoch := &in.Epochs[i]
		if len(epoch.Queries) > remainingQueries {
			return nil, nextwire.ErrPayloadBudget
		}
		remainingQueries -= len(epoch.Queries)
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		reader, err := source.candidateOperation()
		if err != nil {
			return nil, err
		}
		got, err := state.step(ctx, reader, epoch, b)
		if err != nil {
			return nil, err
		}
		out.PeakRetainedAnchors = max(out.PeakRetainedAnchors, got.RetainedAnchors)
		out.PeakRetainedReceipts = max(out.PeakRetainedReceipts, got.RetainedReceipts)
		out.Cuts = append(out.Cuts, *got)
	}
	return out, nil
}

func candidateStartSequence(ctx context.Context, reader candidateObjectReader, in *CandidateFixtureSequenceInput, b CandidateFixtureBudget) (*candidateSequenceState, error) {
	trust, err := checkCandidateInitialTrust(ctx, reader, &in.Initial, b)
	if err != nil {
		return nil, err
	}
	if trust.anchor.body.Horizon != nil || trust.anchor.body.Deletions != nil {
		return nil, ErrHandoverUnsupported
	}
	scope, err := candidateOpenScope(ctx, reader, trust, in.Initial.Identity, b)
	if err != nil {
		return nil, err
	}
	snapshot, err := candidateSnapshot(ctx, reader, scope, trust.anchor, &in.Initial.Snapshot, b)
	if err != nil {
		scope.close()
		return nil, err
	}
	delta, err := candidateCutCoverage(ctx, reader, scope, trust.anchor, &in.InitialCoverage, b)
	if err != nil {
		scope.close()
		return nil, err
	}
	if len(delta.Covered) != 0 || len(delta.Handles) != 0 {
		scope.close()
		return nil, ErrHandoverUnsupported
	}
	entries := []candidateSequenceEntry{{anchor: trust.anchor, covered: delta.Covered}}
	return &candidateSequenceState{scope: scope, snapshot: snapshot, entries: entries}, nil
}

func (s *candidateSequenceState) step(ctx context.Context, reader candidateObjectReader, epoch *CandidateFixtureEpoch, b *CandidateFixtureSequenceBudget) (*CandidateFixtureCutObservation, error) {
	fb := b.Fixture
	if len(epoch.Commits) > fb.Replay.MaxCommits {
		return nil, nextwire.ErrPayloadBudget
	}
	records, err := candidateCommitRecords(ctx, reader, s.scope, epoch.Commits, fb)
	if err != nil {
		return nil, err
	}
	core, err := replayEpochCore(s.scope.trust.anchor, s.snapshot.candidates, records, fb.Replay)
	if err != nil {
		return nil, err
	}
	cut, err := candidateReadSuccessor(ctx, reader, s.scope, &epoch.Cut.Anchor, fb)
	if err != nil {
		return nil, err
	}
	start, err := s.checkRetainedLinks(cut)
	if err != nil {
		return nil, err
	}
	verified, err := candidateVerifyProjection(ctx, reader, s.scope, core, cut, &epoch.Cut, fb)
	if err != nil {
		return nil, err
	}
	total, err := s.advanceRetained(start, verified, b)
	if err != nil {
		return nil, err
	}
	// Same exact key refs/authority were checked, so the existing scoped
	// role and key proof may remain only within this in-memory sequence.
	s.scope.trust.anchor = cut
	s.snapshot = verified.snapshot
	out := &CandidateFixtureCutObservation{Sequence: cut.body.Seq, Anchor: cut.ref, SnapshotDigest: cut.body.SnapshotDigest, Applied: len(core.applied), RetainedAnchors: len(s.entries), RetainedReceipts: total, Late: make([]CandidateFixtureLateObservation, 0, len(epoch.Queries))}
	for i := range epoch.Queries {
		q := &epoch.Queries[i]
		out.Late = append(out.Late, CandidateFixtureLateObservation{Query: *q, State: s.observeLate(q)})
	}
	return out, nil
}
