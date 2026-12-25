package nexttrust_test

import (
	"crypto/sha512"
	"errors"
	"testing"

	"github.com/enbu-net/enbu/pkg/artifact/nexttrust"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
)

var horizonBudget = nexttrust.HorizonBudget{MaxRecords: 16, MaxReceiptEntries: 64, MaxStoredObjects: 32, MaxSnapshotCandidates: 32, MaxPlanEntries: 32}

type horizonFixture struct {
	anchor   *nexttrust.AnchorProof
	snapshot *nexttrust.SuppliedSnapshotEvidence
	delta    *nexttrust.UnauthenticatedCoverageDelta
	plan     *nexttrust.UnauthenticatedDeletionPlan
}

func horizonCut(t *testing.T, r *nexttrust.RootProof, g *nexttrust.GrantProof, authority testDevice, chain []*nexttrust.AnchorProof, horizon *nexttrust.AnchorProof, candidates []nextwire.SnapshotCandidate, cov *nextwire.CoverageDelta, plan []nextwire.ObjectID) horizonFixture {
	t.Helper()
	scope := nextwire.ScopeID{1}
	key := []byte("synthetic horizon key")
	seq := len(chain)
	var prev *nextwire.RecordRef
	skips := []nextwire.RecordRef{}
	if seq > 0 {
		ref := chain[seq-1].Ref()
		prev = &ref
		for n := 1; n <= seq; n *= 2 {
			skips = append(skips, chain[seq-n].Ref())
		}
	}
	a, _, err := nextwire.DecodeAnchorBody(anchorBody(t, r, g, uint64(seq), prev, skips), limit)
	if err != nil {
		t.Fatal(err)
	}
	if horizon != nil {
		ref := horizon.Ref()
		a.Horizon = &ref
	}
	sp, err := nextwire.EncodeSnapshot(candidates, replayPayloadBudget)
	if err != nil {
		t.Fatal(err)
	}
	marker := sha512.Sum384(sp)
	snapshotPack, sid, err := nextwire.EncodePack(r.Workspace(), scope, nextwire.Snapshot, marker[:], limit)
	if err != nil {
		t.Fatal(err)
	}
	a.Snapshot = sid
	a.SnapshotDigest, err = nextwire.SuppliedSnapshotDigest(candidates, scope, key, replayPayloadBudget)
	if err != nil {
		t.Fatal(err)
	}
	cp, err := nextwire.EncodeCoverageDelta(cov, replayPayloadBudget)
	if err != nil {
		t.Fatal(err)
	}
	marker = sha512.Sum384(cp)
	coveragePack, cid, err := nextwire.EncodePack(r.Workspace(), scope, nextwire.Coverage, marker[:], limit)
	if err != nil {
		t.Fatal(err)
	}
	a.Coverage = cid
	var deletionPack, dp []byte
	if plan != nil {
		dp, err = nextwire.EncodeDeletionPlan(plan, replayPayloadBudget)
		if err != nil {
			t.Fatal(err)
		}
		marker = sha512.Sum384(dp)
		var id nextwire.ObjectID
		deletionPack, id, err = nextwire.EncodePack(r.Workspace(), scope, nextwire.Deletions, marker[:], limit)
		if err != nil {
			t.Fatal(err)
		}
		a.Deletions = &id
	}
	body, _, err := nextwire.EncodeAnchorBody(a, limit)
	if err != nil {
		t.Fatal(err)
	}
	cut := anchor(t, g, body, authority)
	spv, err := nexttrust.CheckSuppliedSnapshot(cut, snapshotPack, sp, key, limit, replayPayloadBudget)
	if err != nil {
		t.Fatal(err)
	}
	delta, err := nexttrust.CheckSuppliedCoverageDelta(cut, coveragePack, cp, limit, replayPayloadBudget)
	if err != nil {
		t.Fatal(err)
	}
	var planProof *nexttrust.UnauthenticatedDeletionPlan
	if plan != nil {
		planProof, err = nexttrust.CheckSuppliedDeletionPlan(cut, deletionPack, dp, limit, replayPayloadBudget)
		if err != nil {
			t.Fatal(err)
		}
	}
	return horizonFixture{anchor: cut, snapshot: spv, delta: delta, plan: planProof}
}
func emptyCov() *nextwire.CoverageDelta {
	return &nextwire.CoverageDelta{Covered: []nextwire.StatementID{}, Handles: []nextwire.StatementID{}}
}

type horizonInput struct {
	r       *nexttrust.RootProof
	g       *nexttrust.GrantProof
	d       []testDevice
	source  suppliedCommitFixture
	old     horizonFixture
	covered horizonFixture
	pin     horizonFixture
	window  *nexttrust.SameTermCoverageWindow
	replay  *nexttrust.SuppliedReplayResult
	v       nextwire.VersionID
}

func horizonInputFixture(t *testing.T) horizonInput {
	t.Helper()
	d := devices(t, 2)
	r := genesis(t, 1, []nextwire.RootSigner{rootSigner(d[0], false)}, d[0])
	g := grant(t, r, nil, 1, d[1], d[0])
	v := replayVersion(1, 1)
	old := horizonCut(t, r, g, d[1], nil, nil, []nextwire.SnapshotCandidate{{Version: v, Value: replayValue("live"), Author: d[1].id}}, emptyCov(), nil)
	source := makeReplayCommit(t, r, old.anchor, d[1], 77, nil, replaces(1, v, nil))
	tomb := produced(source, 1)
	candidates := []nextwire.SnapshotCandidate{{Version: tomb, Value: nil, Author: d[1].id}}
	covered := horizonCut(t, r, g, d[1], []*nexttrust.AnchorProof{old.anchor}, nil, candidates, &nextwire.CoverageDelta{Covered: []nextwire.StatementID{source.ref.Statement}, Handles: []nextwire.StatementID{}}, nil)
	pin := horizonCut(t, r, g, d[1], []*nexttrust.AnchorProof{old.anchor, covered.anchor}, covered.anchor, candidates, emptyCov(), nil)
	w, err := nexttrust.CheckSameTermCoverageWindow(pin.anchor, []*nexttrust.AnchorProof{pin.anchor, covered.anchor}, 2)
	if err != nil {
		t.Fatal(err)
	}
	replay, err := nexttrust.ReplaySuppliedEpoch(pin.snapshot, nil, replayWorkBudget)
	if err != nil {
		t.Fatal(err)
	}
	return horizonInput{r: r, g: g, d: d, source: source, old: old, covered: covered, pin: pin, window: w, replay: replay, v: tomb}
}
func (h horizonInput) next(t *testing.T, horizon *nexttrust.AnchorProof, candidates []nextwire.SnapshotCandidate, delta *nextwire.CoverageDelta, plan []nextwire.ObjectID) horizonFixture {
	t.Helper()
	return horizonCut(t, h.r, h.g, h.d[1], []*nexttrust.AnchorProof{h.old.anchor, h.covered.anchor, h.pin.anchor}, horizon, candidates, delta, plan)
}
func (h horizonInput) transition(t *testing.T, c horizonFixture) *nexttrust.SameTermHorizonTransition {
	t.Helper()
	transition, err := nexttrust.CheckSameTermHorizonTransition(h.window, c.anchor)
	if err != nil {
		t.Fatal(err)
	}
	return transition
}
func (h horizonInput) deltas(c horizonFixture) []*nexttrust.UnauthenticatedCoverageDelta {
	return []*nexttrust.UnauthenticatedCoverageDelta{h.pin.delta, h.covered.delta, c.delta}
}

func TestSuppliedTombstoneDropNeedsSoleAndKnownOwnCoverage(t *testing.T) {
	t.Parallel()
	h := horizonInputFixture(t)
	cut := h.next(t, h.pin.anchor, []nextwire.SnapshotCandidate{}, emptyCov(), nil)
	tr := h.transition(t, cut)
	if state, err := nexttrust.ObserveSuppliedTombstoneDrop(tr, h.replay, h.v, h.source.proof, h.covered.delta, 4); err != nil || state != nexttrust.TombstoneEligibleInSuppliedView {
		t.Fatal(state, err)
	}
	if state, err := nexttrust.ObserveSuppliedTombstoneDrop(tr, h.replay, h.v, h.source.proof, nil, 4); err != nil || state != nexttrust.TombstoneOwnCoverageUnknown {
		t.Fatal(state, err)
	}
	if state, err := nexttrust.ObserveSuppliedTombstoneDrop(tr, h.replay, h.v, h.source.proof, h.old.delta, 4); err != nil || state != nexttrust.TombstoneOwnCoverageUnknown {
		t.Fatal(state, err)
	}
	unchanged := h.next(t, h.covered.anchor, []nextwire.SnapshotCandidate{}, emptyCov(), nil)
	if state, err := nexttrust.ObserveSuppliedTombstoneDrop(h.transition(t, unchanged), h.replay, h.v, h.source.proof, h.covered.delta, 4); err != nil || state != nexttrust.TombstoneOwnCoverageRetained {
		t.Fatal(state, err)
	}
	if _, err := nexttrust.ObserveSuppliedTombstoneDrop(tr, h.replay, h.v, h.source.proof, h.pin.delta, 4); !errors.Is(err, nexttrust.ErrReference) {
		t.Fatal(err)
	}
	if _, err := nexttrust.ObserveSuppliedTombstoneDrop(tr, h.replay, h.v, h.source.proof, h.covered.delta, 0); !errors.Is(err, nextwire.ErrPayloadBudget) {
		t.Fatal(err)
	}
	// An existing-artifact concurrent creation with no observed versions
	// stays beside the tombstone; forgetting must not resolve the conflict.
	c := makeReplayCommit(t, h.r, h.pin.anchor, h.d[1], 78, nil, nextwire.Edit{Artifact: h.v.Artifact, Observed: []nextwire.VersionID{}, Value: replayValue("concurrent")})
	conflict, err := nexttrust.ReplaySuppliedEpoch(h.pin.snapshot, []*nexttrust.SuppliedCommitEvidence{c.proof}, replayWorkBudget)
	if err != nil {
		t.Fatal(err)
	}
	if state, err := nexttrust.ObserveSuppliedTombstoneDrop(tr, conflict, h.v, h.source.proof, h.covered.delta, 4); err != nil || state != nexttrust.TombstoneConflictRetained {
		t.Fatal(state, err)
	}
}

func TestSuppliedHorizonNoForgottenExactObjectAndCompleteness(t *testing.T) {
	t.Parallel()
	h := horizonInputFixture(t)
	stored := []nextwire.RecordRef{h.source.ref}
	cut := h.next(t, h.pin.anchor, []nextwire.SnapshotCandidate{}, emptyCov(), nil)
	tr := h.transition(t, cut)
	observe := func(c horizonFixture, refs []nextwire.RecordRef, plan *nexttrust.UnauthenticatedDeletionPlan, want nexttrust.HorizonObservation) {
		t.Helper()
		out, err := nexttrust.ObserveSuppliedNoForgotten(h.transition(t, c), h.deltas(c), refs, c.snapshot, plan, horizonBudget)
		if err != nil || out.State != want {
			t.Fatal(out, err, want)
		}
	}
	observe(cut, stored, nil, nexttrust.HorizonBlockedInSuppliedObjects)
	if out, err := nexttrust.ObserveSuppliedNoForgotten(tr, h.deltas(cut)[:2], stored, cut.snapshot, nil, horizonBudget); err != nil || out.State != nexttrust.HorizonIncompleteEvidence {
		t.Fatal(out, err)
	}
	if _, err := nexttrust.ObserveSuppliedNoForgotten(tr, []*nexttrust.UnauthenticatedCoverageDelta{h.pin.delta, h.pin.delta, cut.delta}, stored, cut.snapshot, nil, horizonBudget); !errors.Is(err, nexttrust.ErrReference) {
		t.Fatal(err)
	}
	withPlan := h.next(t, h.pin.anchor, []nextwire.SnapshotCandidate{}, emptyCov(), []nextwire.ObjectID{h.source.ref.Object})
	observe(withPlan, stored, withPlan.plan, nexttrust.HorizonNoBlockInSuppliedObjects)
	observe(withPlan, stored, nil, nexttrust.HorizonIncompleteEvidence)
	alt := h.source.ref
	alt.Object[0] ^= 1
	observe(withPlan, []nextwire.RecordRef{h.source.ref, alt}, withPlan.plan, nexttrust.HorizonBlockedInSuppliedObjects)
	wrongPlan := h.next(t, h.pin.anchor, []nextwire.SnapshotCandidate{}, emptyCov(), []nextwire.ObjectID{nextwire.ObjectID(h.source.ref.Statement)})
	observe(wrongPlan, stored, wrongPlan.plan, nexttrust.HorizonBlockedInSuppliedObjects)
	held := h.next(t, h.pin.anchor, []nextwire.SnapshotCandidate{{Version: h.v, Value: nil, Author: h.d[1].id}}, emptyCov(), nil)
	observe(held, stored, nil, nexttrust.HorizonNoBlockInSuppliedObjects)
	retained := h.next(t, h.pin.anchor, []nextwire.SnapshotCandidate{}, &nextwire.CoverageDelta{Covered: []nextwire.StatementID{}, Handles: []nextwire.StatementID{h.source.ref.Statement}}, nil)
	observe(retained, stored, nil, nexttrust.HorizonUnresolvedRetainedDuplicate)
	behind := h.next(t, h.old.anchor, []nextwire.SnapshotCandidate{}, emptyCov(), nil)
	if _, err := nexttrust.CheckSameTermHorizonTransition(h.window, behind.anchor); !errors.Is(err, nexttrust.ErrReference) {
		t.Fatal(err)
	}
	low := horizonBudget
	low.MaxReceiptEntries = 0
	if _, err := nexttrust.ObserveSuppliedNoForgotten(tr, h.deltas(cut), stored, cut.snapshot, nil, low); !errors.Is(err, nextwire.ErrPayloadBudget) {
		t.Fatal(err)
	}
}
