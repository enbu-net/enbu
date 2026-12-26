package nexttrust

import (
	"context"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
	"github.com/enbu-net/enbu/pkg/secretmem"
	"github.com/enbu-net/enbu/pkg/signing"
)

// CandidateFirstCutInput contains exactly one ordinary fresh creation
// at an initial empty scope. The reader independently verifies every
// supplied exact locator; no caller-asserted replay/authority/key.
type CandidateFirstCutInput struct {
	Initial         CandidateFixtureInput
	InitialCoverage CandidateFixtureLocator
	Commit          CandidateFixtureLocator
}
type CandidateFirstCutBudget struct {
	Fixture                                   CandidateFixtureBudget
	MaxMaterialBytes, MaxChunks, MaxPlanBytes int
}
type CandidateCutPlan struct {
	Cut     CandidateFixtureCut
	Bundles []CandidateFixtureBundle
}
type CandidateFirstCutPlan = CandidateCutPlan

type CandidateFirstCutObservation struct {
	Anchor                       nextwire.RecordRef
	Version                      nextwire.VersionID
	CoverageCount, HistoryGroups int
	Material                     CandidateFixtureMaterialObservation
}
type candidateFirstCutBase struct {
	scope    *candidateAuthenticatedScope
	snapshot *candidateAuthenticatedSnapshot
	record   *replayRecord
	core     *replayCoreResult
}

// PrepareCandidateFirstCut produces a signed same-term first cut only
// from an actual verified authority and complete fresh creation. It
// performs no publication, retirement, persistent state or pin update.
func PrepareCandidateFirstCut(ctx context.Context, source *CandidateFixtureReader, in *CandidateFirstCutInput, signer signing.Signer, b CandidateFirstCutBudget) (*CandidateFirstCutPlan, error) {
	if source == nil || in == nil || signer == nil {
		return nil, artifact.ErrInvalid
	}
	if b.MaxChunks < 0 || b.MaxChunks > 4096 || b.MaxMaterialBytes < 0 || b.MaxPlanBytes <= 0 {
		return nil, nextwire.ErrPayloadBudget
	}
	return secretmem.Run(func() (*CandidateFirstCutPlan, error) { return prepareCandidateFirstCut(ctx, source, in, signer, b) })
}
func prepareCandidateFirstCut(ctx context.Context, source *CandidateFixtureReader, in *CandidateFirstCutInput, signer signing.Signer, b CandidateFirstCutBudget) (*CandidateFirstCutPlan, error) {
	reader, err := source.candidateOperation()
	if err != nil {
		return nil, err
	}
	base, err := candidateOpenFirstCutBase(ctx, reader, in, b.Fixture)
	if err != nil {
		return nil, err
	}
	defer base.scope.close()
	t := base.scope.trust
	if t.device != t.grant.body.Authority || !signer.Public().Equal(t.card.Key) {
		return nil, artifact.ErrAuthority
	}
	return candidateAuthorFirstCut(ctx, reader, base, &in.Commit, signer, b)
}
func candidateOpenFirstCutBase(ctx context.Context, reader candidateObjectReader, in *CandidateFirstCutInput, b CandidateFixtureBudget) (*candidateFirstCutBase, error) {
	if in == nil || in.Initial.Identity == nil || (in.Initial.PathMode != CandidateFixtureDirectPath && in.Initial.PathMode != CandidateFixturePositionalIndexedPath) || len(in.Initial.Commits) != 0 || in.Initial.Cut != nil || len(in.Initial.MaterialReads) != 0 || b.Replay.MaxCommits < 1 {
		return nil, artifact.ErrInvalid
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	t, err := checkCandidateInitialTrust(ctx, reader, &in.Initial, b)
	if err != nil {
		return nil, err
	}
	s, err := candidateOpenScope(ctx, reader, t, in.Initial.Identity, b)
	if err != nil {
		return nil, err
	}
	keep := false
	defer func() {
		if !keep {
			s.close()
		}
	}()
	snap, err := candidateSnapshot(ctx, reader, s, t.anchor, &in.Initial.Snapshot, b)
	if err != nil {
		return nil, err
	}
	if len(snap.candidates) != 0 || t.anchor.body.Horizon != nil || t.anchor.body.Deletions != nil {
		return nil, ErrHandoverUnsupported
	}
	if err := candidateGenesisHistory(ctx, reader, s, &in.Initial.Snapshot, b); err != nil {
		return nil, err
	}
	delta, err := candidateCutCoverage(ctx, reader, s, t.anchor, &in.InitialCoverage, b)
	if err != nil {
		return nil, err
	}
	if len(delta.Covered) != 0 || len(delta.Handles) != 0 {
		return nil, ErrCandidateCoverageMismatch
	}
	commit, err := candidateCommit(ctx, reader, s, &in.Commit, b)
	if err != nil {
		return nil, err
	}
	record := &commit.record
	if record.changes.Origin != nil || len(record.changes.Edits) != 1 || record.changes.Edits[0].Create == nil || record.changes.Edits[0].Value == nil {
		return nil, ErrHandoverUnsupported
	}
	core, err := replayEpochCore(t.anchor, snap.candidates, []*replayRecord{record}, b.Replay)
	if err != nil {
		return nil, err
	}
	if len(core.applied) != 1 || core.applied[0] != record.ref.Statement || len(core.live) != 1 || core.live[0].Version.Commit != record.ref.Statement || core.live[0].Version.Artifact != record.changes.Edits[0].Artifact || core.live[0].Value == nil {
		return nil, ErrCandidateCoverageMismatch
	}
	keep = true
	return &candidateFirstCutBase{scope: s, snapshot: snap, record: record, core: core}, nil
}
