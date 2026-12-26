package nexttrust

import (
	"context"
	"slices"
	"testing"

	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
	"github.com/enbu-net/enbu/pkg/secretmem"
)

type HistoricalCurrentObservedEditForTest struct {
	Artifact      nextwire.ArtifactID
	Established   []nextwire.VersionID
	Unestablished []nextwire.VersionID
}
type HistoricalCurrentObservedForTest struct {
	Source   nextwire.StatementID
	Current  nextwire.RecordRef
	Edits    []HistoricalCurrentObservedEditForTest
	Selected []ReplayCommitObservation
}

// ObserveHistoricalCurrentObservedForTest independently reads the
// actual direct source and current Snapshot + explicitly selected
// current direct Commits, verifies and replays the latter whole,
// and partitions each signed source observed list. An omitted source
// version is unestablished in this selected view, not proven unknown
// globally. This is not a complete current-head discovery, base proof,
// applicability, import, write or approval.
func ObserveHistoricalCurrentObservedForTest(ctx context.Context, source *CandidateDeltaFixtureReader, w *HistoricalControlWitnessForTest, initial *CandidateFixtureInput, current *CandidateScaleAuthorityReceipt, sourceAnchor nextwire.RecordRef, commit CandidateFixtureLocator, selected []CandidateFixtureLocator, b CandidateFixtureBudget) (*HistoricalCurrentObservedForTest, error) {
	if len(selected) > b.Replay.MaxCommits {
		return nil, nextwire.ErrPayloadBudget
	}
	return secretmem.Run(func() (*HistoricalCurrentObservedForTest, error) {
		a, err := openHistoricalLateAuditForTest(ctx, source, w, initial, current, b)
		if err != nil {
			return nil, err
		}
		seq := slices.Index(a.p.anchors, sourceAnchor)
		if seq < 0 || !candidateScaleReceiptLocator(&commit, commit.Owner, CandidateFixtureCommitRoot) {
			return nil, ErrReference
		}
		scope, r, _, err := a.scoped(ctx, uint64(seq), commit)
		if err != nil {
			return nil, err
		}
		defer scope.close()
		signed, err := candidateCommit(ctx, r, scope, &commit, b)
		if err != nil {
			return nil, err
		}
		edits := signed.record.changes.Edits
		defer clearHistoricalFixtureEditsForTest(edits)
		known, observations, err := a.selectedCurrentKnown(ctx, selected)
		if err != nil {
			return nil, err
		}
		out := &HistoricalCurrentObservedForTest{Source: commit.Owner.Statement, Current: a.latest.ref, Edits: make([]HistoricalCurrentObservedEditForTest, 0, len(edits)), Selected: observations}
		for i := range edits {
			out.Edits = append(out.Edits, historicalObservedPartitionForTest(&edits[i], known))
		}
		return out, nil
	})
}
func (a *historicalLateAuditForTest) selectedCurrentKnown(ctx context.Context, selected []CandidateFixtureLocator) (map[nextwire.VersionID]bool, []ReplayCommitObservation, error) {
	loc := a.p.cut.Snapshot
	scope, r, anchor, err := a.scoped(ctx, a.p.value.Sequence, loc)
	if err != nil {
		return nil, nil, err
	}
	defer scope.close()
	snap, err := candidateSnapshot(ctx, r, scope, anchor, &loc, a.b)
	if err != nil {
		return nil, nil, err
	}
	defer clearHistoricalBaseSnapshotForTest(snap.candidates)
	records := make([]*replayRecord, 0, len(selected))
	defer func() {
		for _, rec := range records {
			clearHistoricalFixtureEditsForTest(rec.changes.Edits)
		}
	}()
	for i := range selected {
		commit := &selected[i]
		if !candidateScaleReceiptLocator(commit, commit.Owner, CandidateFixtureCommitRoot) {
			return nil, nil, ErrReference
		}
		// Reuse exact same current scope and checked control context,
		// permit only this explicitly selected extra data root.
		read := *r
		read.extra = *commit
		res, err := candidateCommit(ctx, &read, scope, commit, a.b)
		if err != nil {
			return nil, nil, err
		}
		records = append(records, &res.record)
	}
	core, err := replayEpochCore(anchor, snap.candidates, records, a.b.Replay)
	if err != nil {
		return nil, nil, err
	}
	// Replay's live output alone omits superseded but known
	// current-epoch outputs. Reconstruct exact known identities
	// from authenticated Snapshot and all applied whole records.
	known := make(map[nextwire.VersionID]bool, len(snap.candidates))
	for _, c := range snap.candidates {
		known[c.Version] = true
	}
	applied := make(map[nextwire.StatementID]bool, len(core.applied))
	for _, id := range core.applied {
		applied[id] = true
	}
	for _, rec := range records {
		if !applied[rec.ref.Statement] {
			continue
		}
		for _, e := range rec.changes.Edits {
			known[nextwire.VersionID{Artifact: e.Artifact, Commit: rec.ref.Statement}] = true
		}
	}
	return known, core.observations, nil
}

func historicalObservedPartitionForTest(edit *nextwire.Edit, known map[nextwire.VersionID]bool) HistoricalCurrentObservedEditForTest {
	row := HistoricalCurrentObservedEditForTest{Artifact: edit.Artifact, Established: []nextwire.VersionID{}, Unestablished: []nextwire.VersionID{}}
	for _, v := range edit.Observed {
		if known[v] {
			row.Established = append(row.Established, v)
		} else {
			row.Unestablished = append(row.Unestablished, v)
		}
	}
	return row
}
func TestHistoricalObservedOrderedPartitionProperties(t *testing.T) {
	t.Parallel()
	artifact := nextwire.ArtifactID{1}
	edit := nextwire.Edit{Artifact: artifact}
	for i := range 6 {
		edit.Observed = append(edit.Observed, nextwire.VersionID{Artifact: artifact, Commit: nextwire.StatementID{byte(6 - i)}})
	}
	for bits := range 64 {
		known := map[nextwire.VersionID]bool{{Artifact: nextwire.ArtifactID{2}, Commit: edit.Observed[0].Commit}: true, {Artifact: artifact, Commit: nextwire.StatementID{0xff}}: true}
		for i, v := range edit.Observed {
			known[v] = bits&(1<<i) != 0
		}
		row := historicalObservedPartitionForTest(&edit, known)
		if len(row.Established)+len(row.Unestablished) != len(edit.Observed) || row.Artifact != artifact {
			t.Fatal(bits, row)
		}
		j, k := 0, 0
		for i, v := range edit.Observed {
			if bits&(1<<i) != 0 {
				if j >= len(row.Established) || row.Established[j] != v {
					t.Fatal(bits, i, row)
				}
				j++
			} else {
				if k >= len(row.Unestablished) || row.Unestablished[k] != v {
					t.Fatal(bits, i, row)
				}
				k++
			}
		}
	}
}
