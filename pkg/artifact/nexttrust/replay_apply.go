package nexttrust

import (
	"sort"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
)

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

func (w *replayWork) result() *replayCoreResult {
	r := &replayCoreResult{anchor: w.anchor, live: make([]nextwire.SnapshotCandidate, 0, len(w.live)), applied: []nextwire.StatementID{}, observations: make([]ReplayCommitObservation, 0, len(w.nodes)), transitionEvidenceNeeded: w.transitionEvidenceNeeded, remainingVersions: w.remainingVersions, remainingDeps: w.remainingDeps}
	for _, v := range w.live {
		r.live = append(r.live, *v)
	}
	sort.Slice(r.live, func(i, j int) bool { return replayCompareVersion(r.live[i].Version, r.live[j].Version) < 0 })
	for _, n := range w.nodes {
		r.observations = append(r.observations, ReplayCommitObservation{Statement: n.commit.ref.Statement, State: n.state})
		if n.state == ReplayAppliedSupplied {
			r.applied = append(r.applied, n.commit.ref.Statement)
		}
	}
	return r
}
