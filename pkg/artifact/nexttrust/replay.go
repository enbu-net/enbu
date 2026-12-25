package nexttrust

import (
	"bytes"
	"errors"
	"sort"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
)

var (
	ErrConflictingSuppliedPlaintext = errors.New("different supplied Changes plaintext for one Commit statement")
	ErrReplayVersionCollision       = errors.New("supplied Commit would replace an existing identical version ID")
)

type ReplayBudget struct {
	MaxCommits, MaxVersions, MaxDependencies int
}

type ReplayObservation uint8

const (
	ReplayUnknown ReplayObservation = iota
	ReplayAppliedSupplied
	ReplayPendingDependencies
	ReplayPendingHistoricalCreation
	ReplayOtherAnchorUnknown
	ReplayAnchorForkObserved
)

type ReplayCommitObservation struct {
	Statement nextwire.StatementID
	State     ReplayObservation
}

// SuppliedReplayResult is the pure set-view of the supplied evidence, not
// a committed application or proof of writer/decryption authorization.
// It preserves live candidate versions including conflicts and tombstones.
type SuppliedReplayResult struct {
	anchor                   *AnchorProof
	live                     []nextwire.SnapshotCandidate
	applied                  []nextwire.StatementID
	appliedCommits           []*SuppliedCommitEvidence
	observations             []ReplayCommitObservation
	transitionEvidenceNeeded bool
}

func (r *SuppliedReplayResult) valid() bool {
	return r != nil && r.anchor.valid() && r.live != nil && r.applied != nil && r.observations != nil
}
func (r *SuppliedReplayResult) LiveVersions() []nextwire.VersionID {
	if !r.valid() {
		return nil
	}
	v := make([]nextwire.VersionID, len(r.live))
	for i := range r.live {
		v[i] = r.live[i].Version
	}
	return v
}
func (r *SuppliedReplayResult) AppliedStatements() []nextwire.StatementID {
	if !r.valid() {
		return nil
	}
	return append([]nextwire.StatementID{}, r.applied...)
}
func (r *SuppliedReplayResult) Observations() []ReplayCommitObservation {
	if !r.valid() {
		return nil
	}
	return append([]ReplayCommitObservation{}, r.observations...)
}
func (r *SuppliedReplayResult) IsTombstone(v nextwire.VersionID) bool {
	if !r.valid() {
		return false
	}
	i := sort.Search(len(r.live), func(i int) bool { return replayCompareVersion(r.live[i].Version, v) >= 0 })
	return i < len(r.live) && r.live[i].Version == v && r.live[i].Value == nil
}

func replayCompareVersion(a, b nextwire.VersionID) int {
	if c := bytes.Compare(a.Artifact[:], b.Artifact[:]); c != 0 {
		return c
	}
	return bytes.Compare(a.Commit[:], b.Commit[:])
}

type replayNode struct {
	commit  *SuppliedCommitEvidence
	missing int
	state   ReplayObservation
}
type replayWork struct {
	anchor                           *AnchorProof
	nodes                            []replayNode
	known                            map[nextwire.VersionID]bool
	live                             map[nextwire.VersionID]*nextwire.SnapshotCandidate
	artifacts                        map[nextwire.ArtifactID]bool
	waitVersion                      map[nextwire.VersionID][]int
	waitArtifact                     map[nextwire.ArtifactID][]int
	ready                            []int
	remainingVersions, remainingDeps int
	transitionEvidenceNeeded         bool
}

// ReplaySuppliedEpoch evaluates the model's known=(Snapshot ∪ W), live=
// known minus R relation on one supplied current-Anchor context. All
// accepted edits in one Commit are applied atomically once its exact
// observed/known-artifact dependencies are satisfied; no dependency is
// satisfied by a pending Commit. The worklist is proportional to inputs
// and dependency edges, independent of caller order. Other Anchor/late
// and unresolved older-creation cases remain pending, never void or
// automatically imported. A budget failure returns no partial result.
// Signatures and exact refs were independently checked by evidence
// constructors; actual writer eligibility and decryption were not.
func ReplaySuppliedEpoch(base *SuppliedSnapshotEvidence, commits []*SuppliedCommitEvidence, budget ReplayBudget) (*SuppliedReplayResult, error) {
	if !base.valid() {
		return nil, artifact.ErrInvalid
	}
	if len(commits) > budget.MaxCommits || len(base.candidates) > budget.MaxVersions || budget.MaxDependencies < 0 {
		return nil, nextwire.ErrPayloadBudget
	}
	nodes, err := replayNodes(base.anchor, commits)
	if err != nil {
		return nil, err
	}
	w := &replayWork{anchor: base.anchor, nodes: nodes, known: make(map[nextwire.VersionID]bool, len(base.candidates)),
		live: make(map[nextwire.VersionID]*nextwire.SnapshotCandidate, len(base.candidates)), artifacts: make(map[nextwire.ArtifactID]bool),
		waitVersion: make(map[nextwire.VersionID][]int), waitArtifact: make(map[nextwire.ArtifactID][]int), remainingVersions: budget.MaxVersions - len(base.candidates), remainingDeps: budget.MaxDependencies}
	for i := range base.candidates {
		v := &base.candidates[i]
		w.known[v.Version] = true
		w.live[v.Version] = v
		w.artifacts[v.Version.Artifact] = true
		if v.Previous != nil || v.Value == nil {
			w.transitionEvidenceNeeded = true
		}
	}
	for i := range nodes {
		if err = w.register(i); err != nil {
			return nil, err
		}
	}
	for len(w.ready) > 0 {
		i := w.ready[0]
		w.ready = w.ready[1:]
		if err = w.apply(i); err != nil {
			return nil, err
		}
	}
	return w.result(), nil
}

func replayNodes(anchor *AnchorProof, commits []*SuppliedCommitEvidence) ([]replayNode, error) {
	unique := make(map[nextwire.StatementID]*SuppliedCommitEvidence, len(commits))
	for _, c := range commits {
		if !c.valid() {
			return nil, artifact.ErrInvalid
		}
		if earlier := unique[c.ref.Statement]; earlier != nil {
			if earlier.plaintextDigest != c.plaintextDigest {
				return nil, ErrConflictingSuppliedPlaintext
			}
			continue
		}
		unique[c.ref.Statement] = c
	}
	nodes := make([]replayNode, 0, len(unique))
	for _, c := range unique {
		state := ReplayPendingDependencies
		if c.anchor.ref.Statement != anchor.ref.Statement {
			state = ReplayOtherAnchorUnknown
			if AnchorSiblingFork(anchor, c.anchor) {
				state = ReplayAnchorForkObserved
			}
		}
		nodes = append(nodes, replayNode{commit: c, state: state})
	}
	sort.Slice(nodes, func(i, j int) bool {
		return bytes.Compare(nodes[i].commit.ref.Statement[:], nodes[j].commit.ref.Statement[:]) < 0
	})
	return nodes, nil
}

func (w *replayWork) register(i int) error {
	n := &w.nodes[i]
	if n.state != ReplayPendingDependencies {
		return nil
	}
	ch := n.commit.changes
	if len(ch.Edits) > w.remainingVersions {
		return nextwire.ErrPayloadBudget
	}
	w.remainingVersions -= len(ch.Edits)
	// A creation under another/unknown Anchor needs an independent verified
	// chain/horizon decision. Never promote it by guessing an old ID.
	for _, e := range ch.Edits {
		if e.Create != nil && e.Create.Anchor != n.commit.anchor.ref {
			n.state = ReplayPendingHistoricalCreation
			return nil
		}
	}
	for j := range ch.Edits {
		e := &ch.Edits[j]
		if err := w.registerEdit(i, e); err != nil {
			return err
		}
	}
	if n.missing == 0 {
		w.ready = append(w.ready, i)
	}
	return nil
}

func (w *replayWork) registerEdit(i int, e *nextwire.Edit) error {
	// The model allows an already-known artifact with an empty observed
	// set. Do not infer it exists from a pending Commit or an origin claim.
	if len(e.Observed) == 0 && e.Create == nil && !w.artifacts[e.Artifact] {
		if w.remainingDeps == 0 {
			return nextwire.ErrPayloadBudget
		}
		w.remainingDeps--
		w.nodes[i].missing++
		w.waitArtifact[e.Artifact] = append(w.waitArtifact[e.Artifact], i)
	}
	if len(e.Observed) > w.remainingDeps {
		return nextwire.ErrPayloadBudget
	}
	w.remainingDeps -= len(e.Observed)
	for _, v := range e.Observed {
		if _, ok := w.known[v]; !ok {
			w.nodes[i].missing++
			w.waitVersion[v] = append(w.waitVersion[v], i)
		}
	}
	return nil
}

func (w *replayWork) awaken(waiting []int) {
	for _, i := range waiting {
		n := &w.nodes[i]
		n.missing--
		if n.missing == 0 {
			w.ready = append(w.ready, i)
		}
	}
}

func (w *replayWork) apply(i int) error {
	n := &w.nodes[i]
	ch := n.commit.changes
	if n.missing != 0 || n.state != ReplayPendingDependencies {
		return artifact.ErrInvalid
	}
	// Check every output first. A malformed collision cannot leave a
	// partly applied multi-artifact Commit even in this local worklist.
	for _, e := range ch.Edits {
		v := nextwire.VersionID{Commit: n.commit.ref.Statement, Artifact: e.Artifact}
		if _, exists := w.known[v]; exists {
			return ErrReplayVersionCollision
		}
	}
	if ch.Origin != nil {
		w.transitionEvidenceNeeded = true
	}
	for _, e := range ch.Edits {
		for _, old := range e.Observed {
			delete(w.live, old)
		}
		v := nextwire.VersionID{Commit: n.commit.ref.Statement, Artifact: e.Artifact}
		// Human-display author certification and retained merge-base
		// projection are cut transitions separate from the set model.
		// Keep the checked signer and do not infer a Previous value.
		candidate := nextwire.SnapshotCandidate{Version: v, Value: e.Value, Author: n.commit.author}
		w.known[v] = true
		w.live[v] = &candidate
		if e.Base != nil || e.Value == nil {
			w.transitionEvidenceNeeded = true
		}
	}
	n.state = ReplayAppliedSupplied
	// Publish *all* outputs to the pure worklist before waking dependencies.
	for _, e := range ch.Edits {
		v := nextwire.VersionID{Commit: n.commit.ref.Statement, Artifact: e.Artifact}
		w.awaken(w.waitVersion[v])
		delete(w.waitVersion, v)
		if !w.artifacts[e.Artifact] {
			w.artifacts[e.Artifact] = true
			w.awaken(w.waitArtifact[e.Artifact])
			delete(w.waitArtifact, e.Artifact)
		}
	}
	return nil
}

func (w *replayWork) result() *SuppliedReplayResult {
	r := &SuppliedReplayResult{anchor: w.anchor, live: make([]nextwire.SnapshotCandidate, 0, len(w.live)), applied: []nextwire.StatementID{}, observations: make([]ReplayCommitObservation, 0, len(w.nodes)), transitionEvidenceNeeded: w.transitionEvidenceNeeded}
	for _, v := range w.live {
		r.live = append(r.live, *v)
	}
	sort.Slice(r.live, func(i, j int) bool { return replayCompareVersion(r.live[i].Version, r.live[j].Version) < 0 })
	for _, n := range w.nodes {
		r.observations = append(r.observations, ReplayCommitObservation{Statement: n.commit.ref.Statement, State: n.state})
		if n.state == ReplayAppliedSupplied {
			r.applied = append(r.applied, n.commit.ref.Statement)
			r.appliedCommits = append(r.appliedCommits, n.commit)
		}
	}
	return r
}
