package nexttrust_test

import (
	"crypto/sha256"
	"errors"
	"slices"
	"testing"

	"github.com/enbu-net/enbu/pkg/artifact/nexttrust"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
)

var handlesBudget = nexttrust.CarryBudget{MaxRecords: 32, MaxComparisons: 128, MaxItems: 2048, MaxBytes: 1 << 20}

func carryFixture(t *testing.T) (*nexttrust.RootProof, *nexttrust.GrantProof, []testDevice, *nexttrust.AnchorProof, *nexttrust.AnchorProof, *nexttrust.SuppliedSnapshotEvidence, nextwire.VersionID, nextwire.VersionID) {
	t.Helper()
	d := devices(t, 3)
	r := genesis(t, 1, []nextwire.RootSigner{rootSigner(d[0], false)}, d[0])
	g := grant(t, r, nil, 1, d[1], d[0])
	old := anchor(t, g, anchorBody(t, r, g, 0, nil, []nextwire.RecordRef{}), d[1])
	key := []byte("scope synthetic")
	a, b := replayVersion(1, 1), replayVersion(2, 2)
	candidates := []nextwire.SnapshotCandidate{{Version: a, Value: replayValue("A"), Author: d[2].id}, {Version: b, Value: replayValue("B"), Author: d[2].id}}
	pack, id := layoutPack(t, r.Workspace(), nextwire.ScopeID{1}, nextwire.Snapshot, 1)
	digest, err := nextwire.SuppliedSnapshotDigest(candidates, nextwire.ScopeID{1}, key, replayPayloadBudget)
	if err != nil {
		t.Fatal(err)
	}
	prev := old.Ref()
	aBody, _, err := nextwire.DecodeAnchorBody(anchorBody(t, r, g, 1, &prev, []nextwire.RecordRef{prev}), limit)
	if err != nil {
		t.Fatal(err)
	}
	aBody.Snapshot = id
	aBody.SnapshotDigest = digest
	body, _, err := nextwire.EncodeAnchorBody(aBody, limit)
	if err != nil {
		t.Fatal(err)
	}
	current := anchor(t, g, body, d[1])
	plain, err := nextwire.EncodeSnapshot(candidates, replayPayloadBudget)
	if err != nil {
		t.Fatal(err)
	}
	e, err := nexttrust.CheckSuppliedSnapshot(current, pack, plain, key, limit, replayPayloadBudget)
	if err != nil {
		t.Fatal(err)
	}
	return r, g, d, old, current, e, a, b
}

func matchOrigin(s suppliedCommitFixture, orig testDevice, reviewed bool) *nextwire.CommitOrigin {
	return &nextwire.CommitOrigin{Commit: s.ref, Author: orig.id, Reviewed: reviewed}
}
func expectCarry(t *testing.T, a, b suppliedCommitFixture, want nexttrust.CarryComparison) {
	t.Helper()
	got, err := nexttrust.CompareSuppliedCarry(a.proof, b.proof, handlesBudget)
	if err != nil || got != want {
		t.Fatal(got, err, want)
	}
}

func TestSuppliedCarryWholeCommitIdentityAndSubset(t *testing.T) {
	t.Parallel()
	r, _, d, old, current, _, a, b := carryFixture(t)
	av := replayValue("A changed")
	bv := replayValue("B changed")
	source := makeReplayCommit(t, r, old, d[2], 11, nil, nextwire.Edit{Artifact: a.Artifact, Observed: []nextwire.VersionID{a, replayVersion(1, 3)}, Value: av}, replaces(2, b, bv))
	// Equivalent material identity even if one representation is inline
	// and the other blob. DEK/chunks are not plaintext identity.
	blob := replayValue("A changed")
	blob.Material = nextwire.ArtifactMaterial{Blob: &nextwire.BlobMaterial{Size: uint64(len(av.Material.Inline)), SHA256: sha256.Sum256(av.Material.Inline), DEK: []byte{1}, Chunks: []nextwire.ObjectID{{1}}}}
	faithful := makeReplayCommit(t, r, current, d[1], 12, matchOrigin(source, d[2], false), replaces(2, b, bv), replaces(1, a, blob))
	expectCarry(t, faithful, source, nexttrust.CarryFaithfulSupplied)
	missingEdit := makeReplayCommit(t, r, current, d[1], 13, matchOrigin(source, d[2], false), replaces(1, a, blob))
	expectCarry(t, missingEdit, source, nexttrust.CarryNoMatch)
	wrongValue := makeReplayCommit(t, r, current, d[1], 14, matchOrigin(source, d[2], false), replaces(1, a, blob), replaces(2, b, replayValue("different")))
	expectCarry(t, wrongValue, source, nexttrust.CarryNoMatch)
	metaOnly := replayValue("B changed")
	metaOnly.Metadata.MediaType = "other"
	mismatch := makeReplayCommit(t, r, current, d[1], 24, matchOrigin(source, d[2], false), replaces(1, a, blob), replaces(2, b, metaOnly))
	expectCarry(t, mismatch, source, nexttrust.CarryNoMatch)
	wrongAuthor := makeReplayCommit(t, r, current, d[1], 15, matchOrigin(source, d[0], false), replaces(1, a, blob), replaces(2, b, bv))
	expectCarry(t, wrongAuthor, source, nexttrust.CarryNoMatch)
	wrongObserved := makeReplayCommit(t, r, current, d[1], 16, matchOrigin(source, d[2], false), replaces(1, replayVersion(1, 99), blob), replaces(2, b, bv))
	expectCarry(t, wrongObserved, source, nexttrust.CarryNoMatch)
	tombstone := makeReplayCommit(t, r, current, d[1], 17, matchOrigin(source, d[2], false), replaces(1, a, blob), replaces(2, b, nil))
	expectCarry(t, tombstone, source, nexttrust.CarryNoMatch)
	reviewed := makeReplayCommit(t, r, current, d[2], 18, matchOrigin(source, d[2], true), replaces(1, a, replayValue("new decision")))
	expectCarry(t, reviewed, source, nexttrust.CarryReviewedSupplied)
	intermediate := makeReplayCommit(t, r, old, d[1], 19, matchOrigin(source, d[2], false), replaces(1, a, blob), replaces(2, b, bv))
	ambiguousReview := makeReplayCommit(t, r, current, d[2], 20, matchOrigin(intermediate, d[2], true), replaces(1, a, replayValue("review")))
	expectCarry(t, ambiguousReview, intermediate, nexttrust.CarryUnresolved)
	if got, err := nexttrust.CompareSuppliedCarry(faithful.proof, source.proof, nexttrust.CarryBudget{MaxComparisons: 1, MaxItems: 100, MaxBytes: 1}); got != nexttrust.CarryUnknown || !errors.Is(err, nextwire.ErrPayloadBudget) {
		t.Fatal(got, err)
	}
}

func TestSuppliedHandlesTransitiveClosureAndMissingSource(t *testing.T) {
	t.Parallel()
	r, g, d, old, current, base, a, b := carryFixture(t)
	av, bv := replayValue("A carried"), replayValue("B carried")
	source := makeReplayCommit(t, r, old, d[2], 31, nil, replaces(1, a, av), replaces(2, b, bv))
	intermediate := makeReplayCommit(t, r, old, d[1], 32, matchOrigin(source, d[2], false), replaces(1, a, av), replaces(2, b, bv))
	covered := makeReplayCommit(t, r, current, d[1], 33, matchOrigin(intermediate, d[2], false), replaces(1, a, av), replaces(2, b, bv))
	identical := makeReplayCommit(t, r, current, d[2], 34, matchOrigin(intermediate, d[2], false), replaces(2, b, bv), replaces(1, a, av))
	forged := makeReplayCommit(t, r, current, d[2], 35, matchOrigin(intermediate, d[2], false), replaces(1, a, replayValue("different")), replaces(2, b, bv))
	if state, err := nexttrust.CompareSuppliedIdenticalImports(covered.proof, identical.proof, handlesBudget); err != nil || state != nexttrust.CarryIdenticalSupplied {
		t.Fatal(state, err)
	}
	if state, err := nexttrust.CompareSuppliedIdenticalImports(covered.proof, forged.proof, handlesBudget); err != nil || state != nexttrust.CarryNoMatch {
		t.Fatal(state, err)
	}
	replay, err := nexttrust.ReplaySuppliedEpoch(base, []*nexttrust.SuppliedCommitEvidence{covered.proof}, replayWorkBudget)
	if err != nil {
		t.Fatal(err)
	}
	pool := []*nexttrust.SuppliedCommitEvidence{source.proof, intermediate.proof, forged.proof, identical.proof, intermediate.proof}
	closure, err := nexttrust.ComputeSuppliedHandles(replay, pool, handlesBudget)
	if err != nil {
		t.Fatal(err)
	}
	got := closure.CertifiedSupplied()
	if len(got) != 3 || !slices.Contains(got, source.ref.Statement) || !slices.Contains(got, intermediate.ref.Statement) || !slices.Contains(got, identical.ref.Statement) || slices.Contains(got, forged.ref.Statement) || len(closure.MissingExactOrigins()) != 0 {
		t.Fatal(got, closure.MissingExactOrigins())
	}
	cut, delta := replayCut(t, r, g, d[1], current, &nextwire.CoverageDelta{Covered: []nextwire.StatementID{covered.ref.Statement}, Handles: got}, nextwire.SnapshotDigest{}, old.Ref())
	if state, err := nexttrust.ObserveSuppliedHandlesSet(closure, cut, delta); err != nil || state != nexttrust.HandlesMatchesSupplied {
		t.Fatal(state, err)
	}
	wrongCut, wrongDelta := replayCut(t, r, g, d[1], current, &nextwire.CoverageDelta{Covered: []nextwire.StatementID{}, Handles: got}, nextwire.SnapshotDigest{}, old.Ref())
	if state, err := nexttrust.ObserveSuppliedHandlesSet(closure, wrongCut, wrongDelta); err != nil || state != nexttrust.HandlesDifferentCoverageSet {
		t.Fatal(state, err)
	}
	closure, err = nexttrust.ComputeSuppliedHandles(replay, pool[1:], handlesBudget)
	if err != nil {
		t.Fatal(err)
	}
	if len(closure.CertifiedSupplied()) != 2 || !slices.Contains(closure.MissingExactOrigins(), source.ref) {
		t.Fatal(closure.CertifiedSupplied(), closure.MissingExactOrigins())
	}
	if state, err := nexttrust.ObserveSuppliedHandlesSet(closure, cut, delta); err != nil || state != nexttrust.HandlesIncompleteEvidence {
		t.Fatal(state, err)
	}
	if out, err := nexttrust.ComputeSuppliedHandles(replay, pool, nexttrust.CarryBudget{MaxRecords: 32, MaxComparisons: 1, MaxItems: 2048, MaxBytes: 1 << 20}); out != nil || !errors.Is(err, nextwire.ErrPayloadBudget) {
		t.Fatal(out, err)
	}
}

func TestSuppliedHandlesCyclesUnresolved(t *testing.T) {
	t.Parallel()
	r, _, d, old, current, base, a, _ := carryFixture(t)
	edit := replaces(1, a, replayValue("same"))
	left := makeReplayCommit(t, r, current, d[2], 41, nil, edit)
	right := makeReplayCommit(t, r, old, d[2], 42, nil, edit)
	// The signed opaque packs can be paired with arbitrary *supplied*
	// plaintext; use this explicit fixture to create a circular claim
	// that cannot be treated as authenticated source history.
	bind := func(f suppliedCommitFixture, pin *nexttrust.AnchorProof, source suppliedCommitFixture) *nexttrust.SuppliedCommitEvidence {
		t.Helper()
		plain, err := nextwire.EncodeChangesPayload(&nextwire.ChangesPayload{ObservedAnchor: pin.Ref(), Origin: matchOrigin(source, d[2], false), Edits: []nextwire.Edit{edit}}, replayPayloadBudget)
		if err != nil {
			t.Fatal(err)
		}
		p, err := nexttrust.CheckSuppliedCommit(pin, f.ref, f.wire, d[2].wire, f.pack, plain, limit, limit, replayPayloadBudget)
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	l, rp := bind(left, current, right), bind(right, old, left)
	replay, err := nexttrust.ReplaySuppliedEpoch(base, []*nexttrust.SuppliedCommitEvidence{l}, replayWorkBudget)
	if err != nil {
		t.Fatal(err)
	}
	closure, err := nexttrust.ComputeSuppliedHandles(replay, []*nexttrust.SuppliedCommitEvidence{rp, rp}, handlesBudget)
	if err != nil {
		t.Fatal(err)
	}
	if len(closure.CertifiedSupplied()) != 0 || len(closure.UnresolvedStatements()) != 2 || !slices.Contains(closure.UnresolvedStatements(), left.ref.Statement) || !slices.Contains(closure.UnresolvedStatements(), right.ref.Statement) {
		t.Fatal(closure.CertifiedSupplied(), closure.UnresolvedStatements())
	}
}

func TestSuppliedHandlesExactOriginAlternateEnvelope(t *testing.T) {
	t.Parallel()
	r, _, d, old, current, base, a, _ := carryFixture(t)
	writer := p256Device(t)
	edit := replaces(1, a, replayValue("same"))
	s1 := makeReplayCommit(t, r, old, writer, 51, nil, edit)
	s2 := makeReplayCommit(t, r, old, writer, 51, nil, edit)
	if s1.ref.Statement != s2.ref.Statement || s1.ref.Object == s2.ref.Object {
		t.Fatal("missing alternate signed object")
	}
	c := makeReplayCommit(t, r, current, d[1], 52, matchOrigin(s2, writer, false), edit)
	expectCarry(t, c, s1, nexttrust.CarryUnresolved)
	expectCarry(t, c, s2, nexttrust.CarryFaithfulSupplied)
	replay, err := nexttrust.ReplaySuppliedEpoch(base, []*nexttrust.SuppliedCommitEvidence{c.proof}, replayWorkBudget)
	if err != nil {
		t.Fatal(err)
	}
	closure, err := nexttrust.ComputeSuppliedHandles(replay, []*nexttrust.SuppliedCommitEvidence{s1.proof}, handlesBudget)
	if err != nil || len(closure.CertifiedSupplied()) != 0 || !slices.Contains(closure.MissingExactOrigins(), s2.ref) {
		t.Fatal(closure, err)
	}
	closure, err = nexttrust.ComputeSuppliedHandles(replay, []*nexttrust.SuppliedCommitEvidence{s1.proof, s2.proof}, handlesBudget)
	if err != nil || len(closure.CertifiedSupplied()) != 1 || closure.CertifiedSupplied()[0] != s2.ref.Statement {
		t.Fatal(closure, err)
	}
}
