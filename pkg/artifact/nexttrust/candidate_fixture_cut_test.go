package nexttrust_test

import (
	"bytes"
	"errors"
	"sort"
	"testing"

	"github.com/enbu-net/enbu/pkg/artifact/nexttrust"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
)

func fixtureCut(t *testing.T, r *nexttrust.RootProof, prior *nextwire.Anchor, prev nextwire.RecordRef, device testDevice, scopeKey []byte, expected []nextwire.SnapshotCandidate, covered []nextwire.StatementID, opt candidateOptions) []nexttrust.CandidateFixtureBundle {
	t.Helper()
	cut := *prior
	cut.Seq = 1
	cut.Previous = &prev
	cut.Horizon = &prev
	cut.Keys.Skips = []nextwire.RecordRef{prev}
	if opt.cutChangedKeys {
		cut.Keys.Generation++
	}
	sort.Slice(covered, func(i, j int) bool { return bytes.Compare(covered[i][:], covered[j][:]) < 0 })
	if opt.cutMissingCoverage {
		covered = covered[:len(covered)-1]
	}
	covPlain, err := nextwire.EncodeCoverageDelta(&nextwire.CoverageDelta{Covered: covered, Handles: []nextwire.StatementID{}}, replayPayloadBudget)
	if err != nil {
		t.Fatal(err)
	}
	covKey := scopeKey
	if opt.cutWrongCoverageKey {
		covKey = bytes.Repeat([]byte{11}, 32)
	}
	covPack, covID := fixtureSealedPack(t, r, cut.Scope, nextwire.Coverage, covKey, covPlain, 12)
	cut.Coverage = covID
	if opt.cutWrongSnapshot {
		expected = expected[:len(expected)-1]
	}
	snapshotPlain, err := nextwire.EncodeSnapshot(expected, replayPayloadBudget)
	if err != nil {
		t.Fatal(err)
	}
	snapPack, snapID := fixtureSealedPack(t, r, cut.Scope, nextwire.Snapshot, scopeKey, snapshotPlain, 13)
	cut.Snapshot = snapID
	cut.SnapshotDigest, err = nextwire.SuppliedSnapshotDigest(expected, cut.Scope, scopeKey, replayPayloadBudget)
	if err != nil {
		t.Fatal(err)
	}
	// Display history is outside the candidate projection check.
	historyPack, historyID := fixtureSealedPack(t, r, cut.Scope, nextwire.HistoryIndex, scopeKey, fixtureEncode(t, []any{[]any{}}), 14)
	cut.History = historyID
	body, _, err := nextwire.EncodeAnchorBody(&cut, limit)
	if err != nil {
		t.Fatal(err)
	}
	raw, ref := signed(t, nextwire.AnchorStatement, body, device)
	return []nexttrust.CandidateFixtureBundle{
		{Role: nexttrust.CandidateFixtureAnchorControl, Owner: ref, Objects: [][]byte{raw}},
		{Role: nexttrust.CandidateFixtureSnapshotRoot, Owner: ref, Objects: [][]byte{snapPack, historyPack}},
		{Role: nexttrust.CandidateFixtureCoverageRoot, Owner: ref, Objects: [][]byte{covPack}},
	}
}

func TestActualCandidateSuccessorAudit(t *testing.T) {
	t.Parallel()
	f := buildCandidateFixture(t, candidateOptions{cut: true})
	out, err := nexttrust.RunCandidateFixtureReplay(t.Context(), f.reader, &f.in, candidateBudget)
	if err != nil || out == nil || out.CheckedSuccessor == nil || *out.CheckedSuccessor != f.in.Cut.Anchor.Owner || out.ViewDigest != f.digest {
		t.Fatal(out, err)
	}
	// An exact successor covering a commit not fetched by this reader is
	// not comparable (no claim of corruption or permission to adopt).
	f.in.Commits = f.in.Commits[:len(f.in.Commits)-1]
	if out, err := nexttrust.RunCandidateFixtureReplay(t.Context(), f.reader, &f.in, candidateBudget); out != nil || !errors.Is(err, nexttrust.ErrCandidateCoverageMismatch) {
		t.Fatal(out, err)
	}
}
func TestCandidateSuccessorAuditRejectsIncompleteOrMismatchedEvidence(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name string
		opt  candidateOptions
		want error
	}{
		{"incomplete coverage", candidateOptions{cut: true, cutMissingCoverage: true}, nexttrust.ErrCandidateCoverageMismatch},
		{"wrong authenticated snapshot", candidateOptions{cut: true, cutWrongSnapshot: true}, nexttrust.ErrSnapshotAuditMismatch},
		{"changed keys", candidateOptions{cut: true, cutChangedKeys: true}, nexttrust.ErrHandoverUnsupported},
		{"wrong coverage encryption key", candidateOptions{cut: true, cutWrongCoverageKey: true}, nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			f := buildCandidateFixture(t, c.opt)
			out, err := nexttrust.RunCandidateFixtureReplay(t.Context(), f.reader, &f.in, candidateBudget)
			if out != nil || err == nil || c.want != nil && !errors.Is(err, c.want) {
				t.Fatal(out, err)
			}
		})
	}
}
