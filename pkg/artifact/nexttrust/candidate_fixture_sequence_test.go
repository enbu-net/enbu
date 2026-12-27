package nexttrust_test

import (
	"errors"
	"fmt"
	"math/bits"
	"testing"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/nexttrust"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
)

type sequenceFixtureState struct {
	setup        *materialFixtureSetup
	refs         []nextwire.RecordRef
	commits      []nextwire.RecordRef
	current      *nextwire.Anchor
	valueVersion nextwire.VersionID
}

func fixtureSequenceScenario(t *testing.T, setup *materialFixtureSetup) candidateBuilt {
	t.Helper()
	s := &sequenceFixtureState{setup: setup, refs: []nextwire.RecordRef{setup.ref}, current: setup.anchor}
	bundles := setup.bundles
	for i := range setup.options.sequenceCuts {
		next := s.step(t, i)
		bundles = append(bundles, next...)
	}
	store, loc, err := nexttrust.BuildCandidateFixtureReader(bundles, nexttrust.CandidateFixtureReaderBudget{MaxRoots: len(bundles), MaxObjects: 64 + 8*setup.options.sequenceCuts, MaxBytes: 8 << 20})
	if err != nil {
		t.Fatal(err)
	}
	in := nexttrust.CandidateFixtureSequenceInput{Initial: nexttrust.CandidateFixtureInput{Genesis: loc[0].Owner, Root: loc[0], Grant: loc[1], Anchor: loc[2], Snapshot: loc[3], Device: setup.device.id, Identity: setup.pair.Identity}, InitialCoverage: loc[4]}
	for i := range setup.options.sequenceCuts {
		start := 5 + 4*i
		in.Epochs = append(in.Epochs, nexttrust.CandidateFixtureEpoch{Commits: loc[start : start+1], Cut: nexttrust.CandidateFixtureCut{Anchor: loc[start+1], Snapshot: loc[start+2], Coverage: loc[start+3]}})
	}
	last := len(in.Epochs) - 1
	in.Epochs[last].Queries = []nexttrust.CandidateFixtureLateQuery{
		{MadeUnder: s.refs[0], Statement: s.commits[0].Statement},
		{MadeUnder: s.refs[last], Statement: s.commits[last].Statement},
		{MadeUnder: s.refs[last], Statement: nextwire.StatementID{255}},
		{MadeUnder: s.refs[last+1], Statement: nextwire.StatementID{1}},
	}
	return candidateBuilt{reader: store, bundles: bundles, locators: loc, sequence: &in}
}
func (s *sequenceFixtureState) step(t *testing.T, i int) []nexttrust.CandidateFixtureBundle {
	t.Helper()
	setup := s.setup
	prev := s.refs[len(s.refs)-1]
	value := replayValue(fmt.Sprintf("value-%03d", i))
	var edit nextwire.Edit
	if i == 0 {
		creation := nextwire.Creation{Anchor: prev, Nonce: artifact.ID{20}}
		edit = nextwire.Edit{Artifact: nextwire.CreatedArtifactID(creation), Create: &creation, Observed: []nextwire.VersionID{}, Value: value}
	} else {
		edit = nextwire.Edit{Artifact: s.valueVersion.Artifact, Observed: []nextwire.VersionID{s.valueVersion}, Value: value}
	}
	commit, ref := fixtureWrite(t, setup.root, s.current.Scope, prev, setup.device, setup.key, byte(20+i), edit)
	s.commits = append(s.commits, ref)
	s.valueVersion = nextwire.VersionID{Artifact: edit.Artifact, Commit: ref.Statement}
	next := s.makeCut(t, prev, i, value, ref)
	return append([]nexttrust.CandidateFixtureBundle{commit}, next...)
}
func (s *sequenceFixtureState) makeCut(t *testing.T, prev nextwire.RecordRef, i int, value *nextwire.ArtifactValue, commit nextwire.RecordRef) []nexttrust.CandidateFixtureBundle {
	t.Helper()
	setup := s.setup
	seq := uint64(i + 1)
	cut := *s.current
	cut.Seq = seq
	cut.Previous = &prev
	cut.Keys.Skips = make([]nextwire.RecordRef, bits.Len64(seq))
	for j := range cut.Keys.Skips {
		cut.Keys.Skips[j] = s.refs[seq-(uint64(1)<<j)]
	}
	if setup.options.sequenceBadSkip && i == setup.options.sequenceCuts-1 && len(cut.Keys.Skips) > 1 {
		cut.Keys.Skips[1] = prev
	}
	retention := max(1, setup.options.sequenceRetention)
	horizon := max(0, i+2-retention)
	if setup.options.sequenceBadHorizon && i == setup.options.sequenceCuts-1 {
		horizon = 0
	}
	cut.Horizon = nil
	if horizon <= i {
		h := s.refs[horizon]
		cut.Horizon = &h
	}
	covered := []nextwire.StatementID{commit.Statement}
	if setup.options.sequenceBadCoverage && i == setup.options.sequenceCuts-1 {
		covered = []nextwire.StatementID{}
	}
	covPlain, err := nextwire.EncodeCoverageDelta(&nextwire.CoverageDelta{Covered: covered, Handles: []nextwire.StatementID{}}, replayPayloadBudget)
	if err != nil {
		t.Fatal(err)
	}
	cov, covID := fixtureSealedPack(t, setup.root, cut.Scope, nextwire.Coverage, setup.key, covPlain, byte(180+i))
	cut.Coverage = covID
	candidates := []nextwire.SnapshotCandidate{{Version: s.valueVersion, Value: value, Author: setup.device.id}}
	snapPlain, err := nextwire.EncodeSnapshot(candidates, replayPayloadBudget)
	if err != nil {
		t.Fatal(err)
	}
	snap, snapID := fixtureSealedPack(t, setup.root, cut.Scope, nextwire.Snapshot, setup.key, snapPlain, byte(100+i))
	cut.Snapshot = snapID
	cut.SnapshotDigest, err = nextwire.SuppliedSnapshotDigest(candidates, cut.Scope, setup.key, replayPayloadBudget)
	if err != nil {
		t.Fatal(err)
	}
	history, historyID := fixtureSealedPack(t, setup.root, cut.Scope, nextwire.HistoryIndex, setup.key, fixtureEncode(t, []any{[]any{}}), byte(10+i))
	cut.History = historyID
	raw, _, err := nextwire.EncodeAnchorBody(&cut, limit)
	if err != nil {
		t.Fatal(err)
	}
	anchor, ref := signed(t, nextwire.AnchorStatement, raw, setup.device)
	s.refs = append(s.refs, ref)
	s.current = &cut
	return []nexttrust.CandidateFixtureBundle{
		{Role: nexttrust.CandidateFixtureAnchorControl, Owner: ref, Objects: [][]byte{anchor}},
		{Role: nexttrust.CandidateFixtureSnapshotRoot, Owner: ref, Objects: [][]byte{snap, history}},
		{Role: nexttrust.CandidateFixtureCoverageRoot, Owner: ref, Objects: [][]byte{cov}},
	}
}
func fixtureSequenceBudget() *nexttrust.CandidateFixtureSequenceBudget {
	return &nexttrust.CandidateFixtureSequenceBudget{Fixture: candidateBudget, MaxCuts: 64, MaxRetainedAnchors: 4, MaxRetainedReceipts: 4, MaxQueries: 4}
}
func TestCandidateSequence60CutsActualBoundedOCIReads(t *testing.T) {
	t.Parallel()
	type counts struct{ m, b int }
	results := make([]counts, 0, 2)
	for _, n := range []int{6, 60} {
		f := buildCandidateFixture(t, candidateOptions{sequenceCuts: n, sequenceRetention: 4})
		reader, r := newFixtureOCIReader(t, &f, fixtureOCIOptions{})
		out, err := nexttrust.RunCandidateFixtureSequence(t.Context(), reader, f.sequence, fixtureSequenceBudget())
		if err != nil || out == nil || len(out.Cuts) != n || out.PeakRetainedAnchors != 4 || out.PeakRetainedReceipts != 4 {
			t.Fatal(out, err)
		}
		for i := range out.Cuts {
			c := &out.Cuts[i]
			if c.Applied != 1 || c.RetainedAnchors != min(i+2, 4) || c.RetainedReceipts != min(i+1, 4) {
				t.Fatal(c)
			}
		}
		last := out.Cuts[n-1]
		want := []nexttrust.CandidateFixtureLateState{nexttrust.CandidateLateUnknown, nexttrust.CandidateLateListed, nexttrust.CandidateLateNotListed, nexttrust.CandidateLateCurrent}
		if len(last.Late) != len(want) {
			t.Fatal(last.Late)
		}
		for i, state := range want {
			if last.Late[i].State != state {
				t.Fatal(last.Late)
			}
		}
		m, b, other := r.counts()
		if other != 0 {
			t.Fatal(other)
		}
		results = append(results, counts{m, b})
		t.Logf("%d cuts: %d exact manifest GETs, %d exact blob GETs, retained anchors=%d receipts=%d", n, m, b, out.PeakRetainedAnchors, out.PeakRetainedReceipts)
	}
	// Bootstrap fixed; each actual new cut reads one Commit manifest
	// (record+Changes), one Anchor, one Snapshot and one Coverage root.
	a, b := results[0], results[1]
	if b.m-a.m != 54*4 || b.b-a.b != 54*5 {
		t.Fatal(results)
	}
}
func TestCandidateSequenceRejectsUnverifiedRetainedSuffix(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name string
		opt  candidateOptions
		want error
	}{
		{"wrong retained higher skip", candidateOptions{sequenceCuts: 6, sequenceRetention: 4, sequenceBadSkip: true}, nexttrust.ErrReference},
		{"backward horizon", candidateOptions{sequenceCuts: 6, sequenceRetention: 4, sequenceBadHorizon: true}, nexttrust.ErrReference},
		{"wrong actual coverage", candidateOptions{sequenceCuts: 6, sequenceRetention: 4, sequenceBadCoverage: true}, nexttrust.ErrCandidateCoverageMismatch},
		{"unbounded signed retention", candidateOptions{sequenceCuts: 6, sequenceRetention: 20}, nextwire.ErrPayloadBudget},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			f := buildCandidateFixture(t, c.opt)
			out, err := nexttrust.RunCandidateFixtureSequence(t.Context(), f.reader, f.sequence, fixtureSequenceBudget())
			if out != nil || !errors.Is(err, c.want) {
				t.Fatal(out, err)
			}
		})
	}
}
