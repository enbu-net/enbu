package nexttrust_test

import (
	"bytes"
	"crypto/sha512"
	"errors"
	"slices"
	"sort"
	"testing"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/nexttrust"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
)

var replayPayloadBudget = nextwire.PayloadBudget{MaxBytes: limit, MaxItems: 1024}
var replayWorkBudget = nexttrust.ReplayBudget{MaxCommits: 32, MaxVersions: 128, MaxDependencies: 128}

func replayValue(name string) *nextwire.ArtifactValue {
	return &nextwire.ArtifactValue{Metadata: nextwire.Metadata{Name: name, Merge: nextwire.MergeOpaque, Tags: []string{}, Annotations: map[string]string{}}, Material: nextwire.ArtifactMaterial{Inline: []byte(name)}}
}
func replayVersion(a, c byte) nextwire.VersionID {
	return nextwire.VersionID{Artifact: nextwire.ArtifactID{a}, Commit: nextwire.StatementID{c}}
}
func replayAnchor(t *testing.T, r *nexttrust.RootProof, g *nexttrust.GrantProof, authority testDevice, candidates []nextwire.SnapshotCandidate, key []byte) (*nexttrust.AnchorProof, *nexttrust.SuppliedSnapshotEvidence) {
	t.Helper()
	pack, id := layoutPack(t, r.Workspace(), nextwire.ScopeID{1}, nextwire.Snapshot, 1)
	digest, err := nextwire.SuppliedSnapshotDigest(candidates, nextwire.ScopeID{1}, key, replayPayloadBudget)
	if err != nil {
		t.Fatal(err)
	}
	a, _, err := nextwire.DecodeAnchorBody(anchorBody(t, r, g, 0, nil, []nextwire.RecordRef{}), limit)
	if err != nil {
		t.Fatal(err)
	}
	a.Snapshot = id
	a.SnapshotDigest = digest
	body, _, err := nextwire.EncodeAnchorBody(a, limit)
	if err != nil {
		t.Fatal(err)
	}
	pin := anchor(t, g, body, authority)
	plain, err := nextwire.EncodeSnapshot(candidates, replayPayloadBudget)
	if err != nil {
		t.Fatal(err)
	}
	proof, err := nexttrust.CheckSuppliedSnapshot(pin, pack, plain, key, limit, replayPayloadBudget)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := nexttrust.CheckSuppliedSnapshot(pin, pack, plain, []byte("bad key"), limit, replayPayloadBudget); !errors.Is(err, nexttrust.ErrSnapshotAuditMismatch) {
		t.Fatal(err)
	}
	return pin, proof
}

type suppliedCommitFixture struct {
	proof             *nexttrust.SuppliedCommitEvidence
	ref               nextwire.RecordRef
	wire, pack, plain []byte
	edits             []nextwire.Edit
}

func makeReplayCommit(t *testing.T, r *nexttrust.RootProof, pin *nexttrust.AnchorProof, writer testDevice, marker byte, origin *nextwire.CommitOrigin, edits ...nextwire.Edit) suppliedCommitFixture {
	t.Helper()
	pack, id := layoutPack(t, r.Workspace(), nextwire.ScopeID{1}, nextwire.Changes, marker)
	plain, err := nextwire.EncodeChangesPayload(&nextwire.ChangesPayload{ObservedAnchor: pin.Ref(), Origin: origin, Edits: edits}, replayPayloadBudget)
	if err != nil {
		t.Fatal(err)
	}
	body, _, err := nextwire.EncodeCommitBody(r.Workspace(), nextwire.ScopeID{1}, pin.Ref(), writer.id, id, limit)
	if err != nil {
		t.Fatal(err)
	}
	sig, err := nextwire.SignStatement(nextwire.CommitStatement, body, writer.card, writer.signer, limit)
	if err != nil {
		t.Fatal(err)
	}
	wire, ref, err := nextwire.EncodeCommitEnvelope(body, sig, limit)
	if err != nil {
		t.Fatal(err)
	}
	proof, err := nexttrust.CheckSuppliedCommit(pin, ref, wire, writer.wire, pack, plain, limit, limit, replayPayloadBudget)
	if err != nil {
		t.Fatal(err)
	}
	return suppliedCommitFixture{proof: proof, ref: ref, wire: wire, pack: pack, plain: plain, edits: edits}
}
func produced(c suppliedCommitFixture, a byte) nextwire.VersionID {
	return nextwire.VersionID{Commit: c.ref.Statement, Artifact: nextwire.ArtifactID{a}}
}
func replaces(a byte, v nextwire.VersionID, value *nextwire.ArtifactValue) nextwire.Edit {
	return nextwire.Edit{Artifact: nextwire.ArtifactID{a}, Observed: []nextwire.VersionID{v}, Value: value}
}
func sortReplayVersions(v []nextwire.VersionID) {
	sort.Slice(v, func(i, j int) bool {
		if c := bytes.Compare(v[i].Artifact[:], v[j].Artifact[:]); c != 0 {
			return c < 0
		}
		return bytes.Compare(v[i].Commit[:], v[j].Commit[:]) < 0
	})
}

// A deliberately simple repeated-scan model (not the production-style
// dependency worklist) for direct current-term edits. It applies no edit
// from a Commit until all of that Commit's observed versions are known.
func referenceReplay(initial []nextwire.SnapshotCandidate, cs []suppliedCommitFixture) ([]nextwire.VersionID, []nextwire.StatementID) {
	known := map[nextwire.VersionID]bool{}
	live := map[nextwire.VersionID]bool{}
	applied := map[nextwire.StatementID]bool{}
	for _, v := range initial {
		known[v.Version] = true
		live[v.Version] = true
	}
	for progress := true; progress; {
		progress = false
		for _, c := range cs {
			if applied[c.ref.Statement] {
				continue
			}
			ready := true
			for _, e := range c.edits {
				for _, v := range e.Observed {
					if !known[v] {
						ready = false
					}
				}
			}
			if !ready {
				continue
			}
			for _, e := range c.edits {
				for _, v := range e.Observed {
					delete(live, v)
				}
				v := nextwire.VersionID{Artifact: e.Artifact, Commit: c.ref.Statement}
				known[v] = true
				live[v] = true
			}
			applied[c.ref.Statement] = true
			progress = true
		}
	}
	vs := make([]nextwire.VersionID, 0, len(live))
	for v := range live {
		vs = append(vs, v)
	}
	sortReplayVersions(vs)
	as := make([]nextwire.StatementID, 0, len(applied))
	for v := range applied {
		as = append(as, v)
	}
	sort.Slice(as, func(i, j int) bool { return bytes.Compare(as[i][:], as[j][:]) < 0 })
	return vs, as
}

func TestSuppliedReplayAllDeliveryPermutationsAndAtomicEdits(t *testing.T) {
	t.Parallel()
	d := devices(t, 3)
	r := genesis(t, 1, []nextwire.RootSigner{rootSigner(d[0], false)}, d[0])
	g := grant(t, r, nil, 1, d[1], d[0])
	key := []byte("synthetic scope key")
	a0, b0 := replayVersion(1, 1), replayVersion(2, 2)
	initial := []nextwire.SnapshotCandidate{{Version: a0, Value: replayValue("A"), Author: d[1].id}, {Version: b0, Value: replayValue("B"), Author: d[1].id}}
	pin, base := replayAnchor(t, r, g, d[1], initial, key)
	c1 := makeReplayCommit(t, r, pin, d[2], 1, nil, replaces(1, a0, replayValue("first A")), replaces(2, b0, nil))
	c2 := makeReplayCommit(t, r, pin, d[2], 2, nil, replaces(1, a0, nil))
	c3 := makeReplayCommit(t, r, pin, d[2], 3, nil, replaces(1, produced(c1, 1), replayValue("third A")), replaces(2, produced(c1, 2), replayValue("third B")))
	c4 := makeReplayCommit(t, r, pin, d[2], 4, nil, replaces(1, a0, replayValue("must not leak")), replaces(2, replayVersion(2, 99), replayValue("unknown B")))
	c5 := makeReplayCommit(t, r, pin, d[2], 5, nil, replaces(1, a0, replayValue("old known A")))
	cs := []suppliedCommitFixture{c1, c2, c3, c4, c5}
	count := 0
	var permute func(int)
	permute = func(i int) {
		if i == len(cs) {
			count++
			wantLive, wantApplied := referenceReplay(initial, cs)
			proofs := make([]*nexttrust.SuppliedCommitEvidence, len(cs))
			for j, c := range cs {
				proofs[j] = c.proof
			}
			result, err := nexttrust.ReplaySuppliedEpoch(base, proofs, replayWorkBudget)
			if err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(result.LiveVersions(), wantLive) || !slices.Equal(result.AppliedStatements(), wantApplied) {
				t.Fatalf("perm %d got %v want %v", count, result.LiveVersions(), wantLive)
			}
			if !result.IsTombstone(produced(c2, 1)) {
				t.Fatal("concurrent tombstone lost")
			}
			if slices.Contains(result.LiveVersions(), produced(c4, 1)) {
				t.Fatal("partly applied unresolved multi-edit Commit")
			}
			for _, obs := range result.Observations() {
				if obs.Statement == c4.ref.Statement && obs.State != nexttrust.ReplayPendingDependencies {
					t.Fatal(obs)
				}
			}
			return
		}
		for j := i; j < len(cs); j++ {
			cs[i], cs[j] = cs[j], cs[i]
			permute(i + 1)
			cs[i], cs[j] = cs[j], cs[i]
		}
	}
	permute(0)
	if count != 120 {
		t.Fatal(count)
	}
	result, err := nexttrust.ReplaySuppliedEpoch(base, []*nexttrust.SuppliedCommitEvidence{c3.proof}, replayWorkBudget)
	if err != nil || len(result.AppliedStatements()) != 0 || !slices.Equal(result.LiveVersions(), []nextwire.VersionID{a0, b0}) {
		t.Fatal(result, err)
	}
	result, err = nexttrust.ReplaySuppliedEpoch(base, []*nexttrust.SuppliedCommitEvidence{c1.proof, c1.proof}, replayWorkBudget)
	if err != nil || len(result.AppliedStatements()) != 1 {
		t.Fatal(result, err)
	}
	if result, err = nexttrust.ReplaySuppliedEpoch(base, []*nexttrust.SuppliedCommitEvidence{c1.proof}, nexttrust.ReplayBudget{MaxCommits: 1, MaxVersions: 4, MaxDependencies: 1}); result != nil || !errors.Is(err, nextwire.ErrPayloadBudget) {
		t.Fatal(result, err)
	}
}

func TestSuppliedReplayDedupAndUnresolvedContexts(t *testing.T) {
	t.Parallel()
	d := devices(t, 2)
	writer := p256Device(t)
	r := genesis(t, 1, []nextwire.RootSigner{rootSigner(d[0], false)}, d[0])
	g := grant(t, r, nil, 1, d[1], d[0])
	key := []byte("synthetic key")
	v := replayVersion(1, 1)
	initial := []nextwire.SnapshotCandidate{{Version: v, Value: replayValue("base"), Author: d[1].id}}
	pin, base := replayAnchor(t, r, g, d[1], initial, key)
	edit := replaces(1, v, replayValue("same"))
	a := makeReplayCommit(t, r, pin, writer, 1, nil, edit)
	b := makeReplayCommit(t, r, pin, writer, 1, nil, edit)
	if a.ref.Statement != b.ref.Statement || a.ref.Object == b.ref.Object {
		t.Fatal("fixture did not yield distinct equivalent envelopes")
	}
	result, err := nexttrust.ReplaySuppliedEpoch(base, []*nexttrust.SuppliedCommitEvidence{b.proof, a.proof}, replayWorkBudget)
	if err != nil || len(result.AppliedStatements()) != 1 {
		t.Fatal(result, err)
	}
	changed := replaces(1, v, replayValue("unbound alternative"))
	plain, err := nextwire.EncodeChangesPayload(&nextwire.ChangesPayload{ObservedAnchor: pin.Ref(), Edits: []nextwire.Edit{changed}}, replayPayloadBudget)
	if err != nil {
		t.Fatal(err)
	}
	alternate, err := nexttrust.CheckSuppliedCommit(pin, a.ref, a.wire, writer.wire, a.pack, plain, limit, limit, replayPayloadBudget)
	if err != nil {
		t.Fatal(err)
	}
	if out, err := nexttrust.ReplaySuppliedEpoch(base, []*nexttrust.SuppliedCommitEvidence{a.proof, alternate}, replayWorkBudget); out != nil || !errors.Is(err, nexttrust.ErrConflictingSuppliedPlaintext) {
		t.Fatal(out, err)
	}
	if _, err := nexttrust.CheckSuppliedCommit(pin, a.ref, a.wire, d[0].wire, a.pack, a.plain, limit, limit, replayPayloadBudget); !errors.Is(err, artifact.ErrAuthority) {
		t.Fatal(err)
	}
	other, _ := layoutPack(t, r.Workspace(), nextwire.ScopeID{1}, nextwire.Changes, 9)
	if _, err := nexttrust.CheckSuppliedCommit(pin, a.ref, a.wire, writer.wire, other, a.plain, limit, limit, replayPayloadBudget); !errors.Is(err, nexttrust.ErrReference) {
		t.Fatal(err)
	}
	fake := nextwire.Creation{Anchor: nextwire.RecordRef{Statement: nextwire.StatementID{9}}, Nonce: artifact.ID{1}}
	old := makeReplayCommit(t, r, pin, writer, 2, nil, nextwire.Edit{Artifact: nextwire.CreatedArtifactID(fake), Create: &fake, Observed: []nextwire.VersionID{}, Value: replayValue("unverified history")})
	fork := anchor(t, g, anchorBody(t, r, g, 0, nil, []nextwire.RecordRef{}), d[1])
	if fork.Ref().Statement == pin.Ref().Statement {
		t.Fatal("fixture fork same statement")
	}
	forkCommit := makeReplayCommit(t, r, fork, writer, 3, nil, edit)
	prev := pin.Ref()
	newer := anchor(t, g, anchorBody(t, r, g, 1, &prev, []nextwire.RecordRef{prev}), d[1])
	otherCommit := makeReplayCommit(t, r, newer, writer, 4, nil, edit)
	out, err := nexttrust.ReplaySuppliedEpoch(base, []*nexttrust.SuppliedCommitEvidence{old.proof, forkCommit.proof, otherCommit.proof}, replayWorkBudget)
	if err != nil || len(out.AppliedStatements()) != 0 {
		t.Fatal(out, err)
	}
	states := map[nextwire.StatementID]nexttrust.ReplayObservation{}
	for _, x := range out.Observations() {
		states[x.Statement] = x.State
	}
	if states[old.ref.Statement] != nexttrust.ReplayPendingHistoricalCreation || states[forkCommit.ref.Statement] != nexttrust.ReplayAnchorForkObserved || states[otherCommit.ref.Statement] != nexttrust.ReplayOtherAnchorUnknown {
		t.Fatal(states)
	}
}

func TestSuppliedReplayKnownArtifactAndHintDependencies(t *testing.T) {
	t.Parallel()
	d := devices(t, 2)
	r := genesis(t, 1, []nextwire.RootSigner{rootSigner(d[0], false)}, d[0])
	g := grant(t, r, nil, 1, d[1], d[0])
	pin, base := replayAnchor(t, r, g, d[1], []nextwire.SnapshotCandidate{}, []byte("scope"))
	creation := nextwire.Creation{Anchor: pin.Ref(), Nonce: artifact.ID{1}}
	id := nextwire.CreatedArtifactID(creation)
	create := makeReplayCommit(t, r, pin, d[1], 1, nil, nextwire.Edit{Artifact: id, Create: &creation, Observed: []nextwire.VersionID{}, Value: replayValue("new")})
	hint := nextwire.VersionID{Artifact: id, Commit: nextwire.StatementID{0xff}}
	imported := makeReplayCommit(t, r, pin, d[1], 2, &nextwire.CommitOrigin{Commit: nextwire.RecordRef{Statement: nextwire.StatementID{0xee}}, Author: d[1].id}, nextwire.Edit{Artifact: id, Observed: []nextwire.VersionID{}, Base: &hint, Value: replayValue("imported")})
	out, err := nexttrust.ReplaySuppliedEpoch(base, []*nexttrust.SuppliedCommitEvidence{imported.proof}, replayWorkBudget)
	if err != nil || len(out.AppliedStatements()) != 0 {
		t.Fatal(out, err)
	}
	out, err = nexttrust.ReplaySuppliedEpoch(base, []*nexttrust.SuppliedCommitEvidence{imported.proof, create.proof}, replayWorkBudget)
	if err != nil || len(out.AppliedStatements()) != 2 || len(out.LiveVersions()) != 2 {
		t.Fatal(out, err)
	}
	// The base hint and origin reference were not observed causal deps or
	// source fetches. This remains shape-only, not writer authorization.
}

func replayCut(t *testing.T, r *nexttrust.RootProof, g *nexttrust.GrantProof, authority testDevice, pin *nexttrust.AnchorProof, delta *nextwire.CoverageDelta, digest nextwire.SnapshotDigest, furtherSkips ...nextwire.RecordRef) (*nexttrust.AnchorProof, *nexttrust.UnauthenticatedCoverageDelta) {
	t.Helper()
	plain, err := nextwire.EncodeCoverageDelta(delta, replayPayloadBudget)
	if err != nil {
		t.Fatal(err)
	}
	marker := sha512.Sum384(plain)
	pack, id, err := nextwire.EncodePack(r.Workspace(), nextwire.ScopeID{1}, nextwire.Coverage, marker[:], limit)
	if err != nil {
		t.Fatal(err)
	}
	ref := pin.Ref()
	a, _, err := nextwire.DecodeAnchorBody(anchorBody(t, r, g, pin.Seq()+1, &ref, append([]nextwire.RecordRef{ref}, furtherSkips...)), limit)
	if err != nil {
		t.Fatal(err)
	}
	a.SnapshotDigest = digest
	a.Coverage = id
	body, _, err := nextwire.EncodeAnchorBody(a, limit)
	if err != nil {
		t.Fatal(err)
	}
	cut := anchor(t, g, body, authority)
	proof, err := nexttrust.CheckSuppliedCoverageDelta(cut, pack, plain, limit, replayPayloadBudget)
	if err != nil {
		t.Fatal(err)
	}
	return cut, proof
}

func TestSuppliedReplayExactCoverageAuditAndTransitionBoundary(t *testing.T) {
	t.Parallel()
	d := devices(t, 2)
	r := genesis(t, 1, []nextwire.RootSigner{rootSigner(d[0], false)}, d[0])
	g := grant(t, r, nil, 1, d[1], d[0])
	key := []byte("scope key")
	v := replayVersion(1, 1)
	initial := []nextwire.SnapshotCandidate{{Version: v, Value: replayValue("base"), Author: d[1].id}}
	pin, base := replayAnchor(t, r, g, d[1], initial, key)
	value := replayValue("changed")
	c := makeReplayCommit(t, r, pin, d[1], 1, nil, replaces(1, v, value))
	replayed, err := nexttrust.ReplaySuppliedEpoch(base, []*nexttrust.SuppliedCommitEvidence{c.proof}, replayWorkBudget)
	if err != nil {
		t.Fatal(err)
	}
	expected := []nextwire.SnapshotCandidate{{Version: produced(c, 1), Value: value, Author: d[1].id}}
	digest, err := nextwire.SuppliedSnapshotDigest(expected, nextwire.ScopeID{1}, key, replayPayloadBudget)
	if err != nil {
		t.Fatal(err)
	}
	cov := &nextwire.CoverageDelta{Covered: []nextwire.StatementID{c.ref.Statement}, Handles: []nextwire.StatementID{}}
	cut, delta := replayCut(t, r, g, d[1], pin, cov, digest)
	if state, err := nexttrust.ObserveSuppliedReplayAudit(replayed, cut, delta, key, replayPayloadBudget); err != nil || state != nexttrust.ReplayAuditMatchingSuppliedView {
		t.Fatal(state, err)
	}
	if state, err := nexttrust.ObserveSuppliedReplayAudit(replayed, cut, delta, []byte("wrong supplied key"), replayPayloadBudget); err != nil || state != nexttrust.ReplayAuditDifferentSuppliedView {
		t.Fatal(state, err)
	}
	cut2, delta2 := replayCut(t, r, g, d[1], pin, &nextwire.CoverageDelta{Covered: []nextwire.StatementID{}, Handles: []nextwire.StatementID{}}, digest)
	if state, err := nexttrust.ObserveSuppliedReplayAudit(replayed, cut2, delta2, key, replayPayloadBudget); err != nil || state != nexttrust.ReplayAuditDifferentCoverageSet {
		t.Fatal(state, err)
	}
	if _, err := nexttrust.ObserveSuppliedReplayAudit(replayed, cut, delta2, key, replayPayloadBudget); !errors.Is(err, nexttrust.ErrReference) {
		t.Fatal(err)
	}
	deleteCommit := makeReplayCommit(t, r, pin, d[1], 2, nil, replaces(1, v, nil))
	deleted, err := nexttrust.ReplaySuppliedEpoch(base, []*nexttrust.SuppliedCommitEvidence{deleteCommit.proof}, replayWorkBudget)
	if err != nil {
		t.Fatal(err)
	}
	cut, delta = replayCut(t, r, g, d[1], pin, &nextwire.CoverageDelta{Covered: []nextwire.StatementID{deleteCommit.ref.Statement}, Handles: []nextwire.StatementID{}}, digest)
	if state, err := nexttrust.ObserveSuppliedReplayAudit(deleted, cut, delta, key, replayPayloadBudget); err != nil || state != nexttrust.ReplayAuditNeedsTransitionEvidence {
		t.Fatal(state, err)
	}
}
