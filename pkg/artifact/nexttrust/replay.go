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

// replayRecord is private mathematical input, not an authorization type.
// Separate supplied-observation and candidate-fixture authenticated
// constructors build it only inside their own boundaries; a supplied
// proof cannot be cast into a candidate-authenticated evidence type.
type replayRecord struct {
	anchor          *AnchorProof
	ref             nextwire.RecordRef
	author          nextwire.DeviceID
	changes         *nextwire.ChangesPayload
	plaintextDigest [32]byte
}

func (c *replayRecord) valid() bool { return c != nil && c.anchor.valid() && c.changes != nil }

type replayCoreResult struct {
	// Remaining local replay resource allowance after registering the
	// entire supplied set. Internal observation only, not authorization.
	remainingVersions, remainingDeps int
	anchor                           *AnchorProof
	live                             []nextwire.SnapshotCandidate
	applied                          []nextwire.StatementID
	observations                     []ReplayCommitObservation
	transitionEvidenceNeeded         bool
}

type replayNode struct {
	commit  *replayRecord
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
	if len(commits) > budget.MaxCommits {
		return nil, nextwire.ErrPayloadBudget
	}
	records := make([]*replayRecord, len(commits))
	byStatement := make(map[nextwire.StatementID]*SuppliedCommitEvidence, len(commits))
	for i, c := range commits {
		if !c.valid() {
			return nil, artifact.ErrInvalid
		}
		records[i] = &replayRecord{anchor: c.anchor, ref: c.ref, author: c.author, changes: c.changes, plaintextDigest: c.plaintextDigest}
		if byStatement[c.ref.Statement] == nil {
			byStatement[c.ref.Statement] = c
		}
	}
	core, err := replayEpochCore(base.anchor, base.candidates, records, budget)
	if err != nil {
		return nil, err
	}
	out := &SuppliedReplayResult{anchor: core.anchor, live: core.live, applied: core.applied, observations: core.observations, transitionEvidenceNeeded: core.transitionEvidenceNeeded}
	for _, id := range core.applied {
		out.appliedCommits = append(out.appliedCommits, byStatement[id])
	}
	return out, nil
}

func replayEpochCore(anchor *AnchorProof, candidates []nextwire.SnapshotCandidate, commits []*replayRecord, budget ReplayBudget) (*replayCoreResult, error) {
	if !anchor.valid() || candidates == nil {
		return nil, artifact.ErrInvalid
	}
	if len(commits) > budget.MaxCommits || len(candidates) > budget.MaxVersions || budget.MaxDependencies < 0 {
		return nil, nextwire.ErrPayloadBudget
	}
	nodes, err := replayNodes(anchor, commits)
	if err != nil {
		return nil, err
	}
	w := &replayWork{anchor: anchor, nodes: nodes, known: make(map[nextwire.VersionID]bool, len(candidates)),
		live: make(map[nextwire.VersionID]*nextwire.SnapshotCandidate, len(candidates)), artifacts: make(map[nextwire.ArtifactID]bool),
		waitVersion: make(map[nextwire.VersionID][]int), waitArtifact: make(map[nextwire.ArtifactID][]int), remainingVersions: budget.MaxVersions - len(candidates), remainingDeps: budget.MaxDependencies}
	for i := range candidates {
		v := &candidates[i]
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

func replayNodes(anchor *AnchorProof, commits []*replayRecord) ([]replayNode, error) {
	unique := make(map[nextwire.StatementID]*replayRecord, len(commits))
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
