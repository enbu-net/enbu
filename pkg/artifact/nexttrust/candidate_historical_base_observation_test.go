package nexttrust

import (
	"context"
	"slices"

	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
	"github.com/enbu-net/enbu/pkg/secretmem"
)

type HistoricalBaseModeForTest uint8

const (
	HistoricalBaseCurrentSnapshotForTest HistoricalBaseModeForTest = iota + 1
	HistoricalBaseRetainedSnapshotForTest
	HistoricalBaseRetainedCoveredCommitForTest
)

type HistoricalBaseStateForTest uint8

const (
	HistoricalBaseUnknownForTest HistoricalBaseStateForTest = iota
	HistoricalBaseKnownCurrentSnapshotForTest
	HistoricalBaseKnownRetainedSnapshotForTest
	HistoricalBaseKnownRetainedCoveredCommitForTest
)

// HistoricalBaseWitnessForTest selects exactly one explicit proof
// route for one signed base reference. No fallback discovery.
type HistoricalBaseWitnessForTest struct {
	Mode     HistoricalBaseModeForTest
	Anchor   nextwire.RecordRef
	Root     CandidateFixtureLocator
	Coverage []CandidateFixtureLocator
}

type HistoricalBaseObservationForTest struct {
	Base                 nextwire.VersionID
	State                HistoricalBaseStateForTest
	ValuePresent         bool
	ObservedContainsBase bool
}

// ObserveHistoricalDirectBaseForTest derives one base from the actual
// signed direct source, then checks exact version identity rather than
// artifact presence, a history row, Previous or Coverage alone. It
// does not resolve all observations, establish material readability,
// approve an import, write or advance trusted state.
func ObserveHistoricalDirectBaseForTest(ctx context.Context, source *CandidateDeltaFixtureReader, w *HistoricalControlWitnessForTest, initial *CandidateFixtureInput, current *CandidateScaleAuthorityReceipt, sourceAnchor nextwire.RecordRef, commit CandidateFixtureLocator, witness HistoricalBaseWitnessForTest, b CandidateFixtureBudget) (*HistoricalBaseObservationForTest, error) {
	return secretmem.Run(func() (*HistoricalBaseObservationForTest, error) {
		a, err := openHistoricalLateAuditForTest(ctx, source, w, initial, current, b)
		if err != nil {
			return nil, err
		}
		sourceSeq := slices.Index(a.p.anchors, sourceAnchor)
		if sourceSeq < 0 || !candidateScaleReceiptLocator(&commit, commit.Owner, CandidateFixtureCommitRoot) {
			return nil, ErrReference
		}
		scope, r, _, err := a.scoped(ctx, uint64(sourceSeq), commit)
		if err != nil {
			return nil, err
		}
		defer scope.close()
		checked, err := candidateCommit(ctx, r, scope, &commit, b)
		if err != nil {
			return nil, err
		}
		edits := checked.record.changes.Edits
		defer clearHistoricalFixtureEditsForTest(edits)
		if len(edits) != 1 || edits[0].Base == nil || edits[0].Create != nil {
			return nil, ErrHandoverUnsupported
		}
		out := &HistoricalBaseObservationForTest{Base: *edits[0].Base, ObservedContainsBase: slices.Contains(edits[0].Observed, *edits[0].Base)}
		href := a.latest.ref
		if a.latest.body.Horizon != nil {
			href = *a.latest.body.Horizon
		}
		horizon := slices.Index(a.p.anchors, href)
		seq := slices.Index(a.p.anchors, witness.Anchor)
		if horizon < 0 || seq < 0 || uint64(horizon) > a.latest.body.Seq || uint64(seq) > a.latest.body.Seq {
			return nil, ErrReference
		}
		switch witness.Mode {
		case HistoricalBaseCurrentSnapshotForTest, HistoricalBaseRetainedSnapshotForTest:
			if len(witness.Coverage) != 0 || !candidateScaleReceiptLocator(&witness.Root, witness.Anchor, CandidateFixtureSnapshotRoot) {
				return nil, ErrReference
			}
			if witness.Mode == HistoricalBaseCurrentSnapshotForTest {
				if uint64(seq) != a.latest.body.Seq || witness.Root != a.p.cut.Snapshot {
					return nil, ErrReference
				}
			} else if uint64(seq) >= a.latest.body.Seq {
				return nil, ErrReference
			}
			if seq < horizon {
				return out, nil
			}
			err = a.observeBaseSnapshot(ctx, uint64(seq), witness, out)
		case HistoricalBaseRetainedCoveredCommitForTest:
			if !candidateScaleReceiptLocator(&witness.Root, witness.Root.Owner, CandidateFixtureCommitRoot) || witness.Root.Owner.Statement != out.Base.Commit {
				return nil, ErrReference
			}
			if uint64(seq) >= a.latest.body.Seq || seq+1 < horizon {
				return out, nil
			}
			err = a.observeBaseCoveredCommit(ctx, uint64(seq), witness, out)
		default:
			return nil, ErrReference
		}
		if err != nil {
			return out, err
		}
		return out, nil
	})
}
func clearHistoricalBaseValueForTest(v *nextwire.ArtifactValue) {
	if v == nil {
		return
	}
	clear(v.Material.Inline)
	if v.Material.Blob != nil {
		clear(v.Material.Blob.DEK)
	}
}
func clearHistoricalBaseSnapshotForTest(candidates []nextwire.SnapshotCandidate) {
	for i := range candidates {
		c := &candidates[i]
		clearHistoricalBaseValueForTest(c.Value)
		if c.Previous != nil {
			clearHistoricalBaseValueForTest(&c.Previous.Value)
		}
	}
}
func (a *historicalLateAuditForTest) observeBaseSnapshot(ctx context.Context, seq uint64, w HistoricalBaseWitnessForTest, out *HistoricalBaseObservationForTest) error {
	scope, r, anchor, err := a.scoped(ctx, seq, w.Root)
	if err != nil {
		return err
	}
	defer scope.close()
	snap, err := candidateSnapshot(ctx, r, scope, anchor, &w.Root, a.b)
	if err != nil {
		return err
	}
	defer clearHistoricalBaseSnapshotForTest(snap.candidates)
	for i := range snap.candidates {
		c := &snap.candidates[i]
		if c.Version != out.Base {
			continue
		}
		out.ValuePresent = c.Value != nil
		out.State = HistoricalBaseKnownRetainedSnapshotForTest
		if w.Mode == HistoricalBaseCurrentSnapshotForTest {
			out.State = HistoricalBaseKnownCurrentSnapshotForTest
		}
		break
	}
	return nil
}
func (a *historicalLateAuditForTest) observeBaseCoveredCommit(ctx context.Context, seq uint64, w HistoricalBaseWitnessForTest, out *HistoricalBaseObservationForTest) error {
	scope, r, _, err := a.scoped(ctx, seq, w.Root)
	if err != nil {
		return err
	}
	defer scope.close()
	checked, err := candidateCommit(ctx, r, scope, &w.Root, a.b)
	if err != nil {
		return err
	}
	edits := checked.record.changes.Edits
	defer clearHistoricalFixtureEditsForTest(edits)
	for i := range edits {
		e := &edits[i]
		if e.Artifact != out.Base.Artifact {
			continue
		}
		var coverage HistoricalLateSourceObservationForTest
		if err = a.coverage(ctx, seq, out.Base.Commit, w.Coverage, &coverage); err != nil {
			return err
		}
		if coverage.Coverage == HistoricalLateCoveredForTest {
			out.State = HistoricalBaseKnownRetainedCoveredCommitForTest
			out.ValuePresent = e.Value != nil
		}
		break
	}
	return nil
}
