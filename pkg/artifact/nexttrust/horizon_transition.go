package nexttrust

import (
	"bytes"
	"math"
	"sort"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
)

// SameTermHorizonTransition checks the exact named horizon moves forward
// along the checked retained path (or to its exact same-term successor).
// It neither advances a pin nor authorizes moving/deleting storage roots.
type SameTermHorizonTransition struct {
	window  *SameTermCoverageWindow
	cut     *AnchorProof
	horizon *AnchorProof
}

func (t *SameTermHorizonTransition) valid() bool {
	return t != nil && t.window.valid() && t.cut.valid() && t.horizon.valid()
}
func CheckSameTermHorizonTransition(w *SameTermCoverageWindow, cut *AnchorProof) (*SameTermHorizonTransition, error) {
	if !w.valid() || !cut.valid() {
		return nil, artifact.ErrInvalid
	}
	if !sameTerm(w.pin, cut) || w.pin.body.Seq == math.MaxUint64 || cut.body.Seq != w.pin.body.Seq+1 {
		return nil, ErrHandoverUnsupported
	}
	if cut.body.Previous == nil || *cut.body.Previous != w.pin.ref {
		return nil, ErrReference
	}
	horizon := cut
	if cut.body.Horizon != nil {
		horizon = nil
		for _, a := range w.positions {
			if a.ref == *cut.body.Horizon {
				horizon = a
				break
			}
		}
		if horizon == nil {
			return nil, ErrReference
		}
	}
	return &SameTermHorizonTransition{window: w, cut: cut, horizon: horizon}, nil
}

// UnauthenticatedDeletionPlan checks the exact opaque signed-cut Pack
// reference/header plus independently supplied canonical plaintext object
// ID list. It does not establish decryption or deletion eligibility.
type UnauthenticatedDeletionPlan struct {
	cut *AnchorProof
	ids []nextwire.ObjectID
}

func (d *UnauthenticatedDeletionPlan) valid() bool { return d != nil && d.cut.valid() && d.ids != nil }
func CheckSuppliedDeletionPlan(cut *AnchorProof, pack, plain []byte, maxPackBytes int, budget nextwire.PayloadBudget) (*UnauthenticatedDeletionPlan, error) {
	if !cut.valid() || cut.body.Deletions == nil {
		return nil, artifact.ErrInvalid
	}
	if len(pack) > maxPackBytes {
		return nil, nextwire.ErrPayloadBudget
	}
	if _, err := checkExactPack(cut, *cut.body.Deletions, nextwire.Deletions, pack, maxPackBytes); err != nil {
		return nil, err
	}
	ids, err := nextwire.DecodeDeletionPlan(plain, budget)
	if err != nil {
		return nil, err
	}
	return &UnauthenticatedDeletionPlan{cut: cut, ids: ids}, nil
}

type TombstoneDropObservation uint8

const (
	TombstoneDropUnknown TombstoneDropObservation = iota
	TombstoneNotLive
	TombstoneConflictRetained
	TombstoneOwnCoverageUnknown
	TombstoneOwnCoverageRetained
	TombstoneEligibleInSuppliedView
)

// ObserveSuppliedTombstoneDrop requires the target be the sole live
// tombstone of its artifact AND its exact source Commit's supplied
// Coverage cut be older than the proposed horizon. Unknown/forgotten
// receipt evidence stays unknown; no removal is performed. This only
// classifies the supplied replay view and unbound supplied delta.
func ObserveSuppliedTombstoneDrop(t *SameTermHorizonTransition, replay *SuppliedReplayResult, v nextwire.VersionID, source *SuppliedCommitEvidence, coverage *UnauthenticatedCoverageDelta, maxEdits int) (TombstoneDropObservation, error) {
	if !t.valid() || !replay.valid() || replay.anchor.ref != t.window.pin.ref {
		return TombstoneDropUnknown, artifact.ErrInvalid
	}
	i := sort.Search(len(replay.live), func(i int) bool { return replayCompareVersion(replay.live[i].Version, v) >= 0 })
	if i == len(replay.live) || replay.live[i].Version != v || replay.live[i].Value != nil {
		return TombstoneNotLive, nil
	}
	if i > 0 && replay.live[i-1].Version.Artifact == v.Artifact || i+1 < len(replay.live) && replay.live[i+1].Version.Artifact == v.Artifact {
		return TombstoneConflictRetained, nil
	}
	if source == nil || coverage == nil {
		return TombstoneOwnCoverageUnknown, nil
	}
	if !source.valid() || !coverage.valid() || source.ref.Statement != v.Commit {
		return TombstoneDropUnknown, ErrReference
	}
	if maxEdits < 0 || len(source.changes.Edits) > maxEdits {
		return TombstoneDropUnknown, nextwire.ErrPayloadBudget
	}
	found := false
	for _, e := range source.changes.Edits {
		if e.Artifact == v.Artifact && e.Value == nil {
			found = true
			break
		}
	}
	if !found {
		return TombstoneDropUnknown, ErrLink
	}
	if !t.containsCut(coverage.cut) {
		return TombstoneOwnCoverageUnknown, nil
	}
	if coverage.cut.body.Previous == nil || *coverage.cut.body.Previous != source.anchor.ref || !sameTerm(source.anchor, coverage.cut) || source.anchor.body.Seq == math.MaxUint64 || coverage.cut.body.Seq != source.anchor.body.Seq+1 {
		return TombstoneDropUnknown, ErrReference
	}
	if !coverage.delta.ContainsCovered(v.Commit) {
		return TombstoneOwnCoverageUnknown, nil
	}
	if coverage.cut.body.Seq >= t.horizon.body.Seq {
		return TombstoneOwnCoverageRetained, nil
	}
	return TombstoneEligibleInSuppliedView, nil
}
func (t *SameTermHorizonTransition) containsCut(cut *AnchorProof) bool {
	if cut.ref == t.cut.ref {
		return true
	}
	known := t.window.positions[cut.body.Seq]
	return known != nil && known.ref == cut.ref
}

type HorizonObservation uint8

const (
	HorizonUnknown HorizonObservation = iota
	HorizonIncompleteEvidence
	HorizonBlockedInSuppliedObjects
	HorizonUnresolvedRetainedDuplicate
	HorizonNoBlockInSuppliedObjects
)

type HorizonBudget struct{ MaxRecords, MaxReceiptEntries, MaxStoredObjects, MaxSnapshotCandidates, MaxPlanEntries int }
type SuppliedHorizonObservation struct {
	State      HorizonObservation
	Blocked    []nextwire.RecordRef
	Unresolved []nextwire.RecordRef
}

type horizonReceipts struct{ forgotten, retained bool }

// ObserveSuppliedNoForgotten checks complete *supplied* exact Coverage
// deltas for every old-window cut plus the proposed successor. Stored
// object references are explicit supplied observations, not inferred to
// be the complete network listing. A stored object with a forgotten
// receipt must be held by the supplied new candidate Snapshot or named
// by exact object ID in the supplied deletion plan. The prose allows
// retained duplicate receipts while the next_cut model conservatively
// checks any forgotten receipt, so such cases remain unresolved. This
// is a candidate comparison, not deletion/authorization/horizon advance.
func ObserveSuppliedNoForgotten(t *SameTermHorizonTransition, deltas []*UnauthenticatedCoverageDelta, stored []nextwire.RecordRef, snapshot *SuppliedSnapshotEvidence, plan *UnauthenticatedDeletionPlan, budget HorizonBudget) (SuppliedHorizonObservation, error) {
	if !t.valid() || !snapshot.valid() || snapshot.anchor.ref != t.cut.ref {
		return SuppliedHorizonObservation{}, artifact.ErrInvalid
	}
	if budget.MaxRecords < 0 || budget.MaxReceiptEntries < 0 || budget.MaxStoredObjects < 0 || budget.MaxSnapshotCandidates < 0 || budget.MaxPlanEntries < 0 || len(snapshot.candidates) > budget.MaxSnapshotCandidates || (plan != nil && len(plan.ids) > budget.MaxPlanEntries) || len(deltas) > budget.MaxRecords || len(stored) > budget.MaxStoredObjects {
		return SuppliedHorizonObservation{}, nextwire.ErrPayloadBudget
	}
	if len(deltas)-1 != len(t.window.positions) || t.cut.body.Deletions != nil && plan == nil {
		return SuppliedHorizonObservation{State: HorizonIncompleteEvidence}, nil
	}
	if plan != nil && (!plan.valid() || plan.cut.ref != t.cut.ref || t.cut.body.Deletions == nil) {
		return SuppliedHorizonObservation{}, ErrReference
	}
	receipts, err := collectHorizonReceipts(t, deltas, budget.MaxReceiptEntries)
	if err != nil {
		return SuppliedHorizonObservation{}, err
	}
	return compareForgottenObjects(receipts, stored, snapshot, plan), nil
}

func collectHorizonReceipts(t *SameTermHorizonTransition, deltas []*UnauthenticatedCoverageDelta, remaining int) (map[nextwire.StatementID]horizonReceipts, error) {
	seen := make(map[nextwire.RecordRef]bool, len(deltas))
	out := make(map[nextwire.StatementID]horizonReceipts)
	for _, d := range deltas {
		if !d.valid() || !t.containsCut(d.cut) || seen[d.cut.ref] {
			return nil, ErrReference
		}
		seen[d.cut.ref] = true
		if len(d.delta.Covered) > remaining {
			return nil, nextwire.ErrPayloadBudget
		}
		remaining -= len(d.delta.Covered)
		if len(d.delta.Handles) > remaining {
			return nil, nextwire.ErrPayloadBudget
		}
		remaining -= len(d.delta.Handles)
		forgotten := d.cut.body.Seq < t.horizon.body.Seq
		for _, id := range d.delta.Covered {
			markHorizonReceipt(out, id, forgotten)
		}
		for _, id := range d.delta.Handles {
			markHorizonReceipt(out, id, forgotten)
		}
	}
	return out, nil
}
func markHorizonReceipt(m map[nextwire.StatementID]horizonReceipts, id nextwire.StatementID, forgotten bool) {
	v := m[id]
	if forgotten {
		v.forgotten = true
	} else {
		v.retained = true
	}
	m[id] = v
}

func compareForgottenObjects(receipts map[nextwire.StatementID]horizonReceipts, stored []nextwire.RecordRef, snapshot *SuppliedSnapshotEvidence, plan *UnauthenticatedDeletionPlan) SuppliedHorizonObservation {
	held := make(map[nextwire.StatementID]bool, len(snapshot.candidates))
	for i := range snapshot.candidates {
		held[snapshot.candidates[i].Version.Commit] = true
	}
	planned := make(map[nextwire.ObjectID]bool)
	if plan != nil {
		for _, id := range plan.ids {
			planned[id] = true
		}
	}
	out := SuppliedHorizonObservation{State: HorizonNoBlockInSuppliedObjects, Blocked: []nextwire.RecordRef{}, Unresolved: []nextwire.RecordRef{}}
	seen := make(map[nextwire.RecordRef]bool, len(stored))
	for _, ref := range stored {
		if seen[ref] {
			continue
		}
		seen[ref] = true
		status := receipts[ref.Statement]
		if !status.forgotten || held[ref.Statement] || planned[ref.Object] {
			continue
		}
		if status.retained {
			out.Unresolved = append(out.Unresolved, ref)
		} else {
			out.Blocked = append(out.Blocked, ref)
		}
	}
	if len(out.Blocked) > 0 {
		out.State = HorizonBlockedInSuppliedObjects
	} else if len(out.Unresolved) > 0 {
		out.State = HorizonUnresolvedRetainedDuplicate
	}
	sortRefs(out.Blocked)
	sortRefs(out.Unresolved)
	return out
}
func sortRefs(refs []nextwire.RecordRef) {
	sort.Slice(refs, func(i, j int) bool {
		if c := bytes.Compare(refs[i].Statement[:], refs[j].Statement[:]); c != 0 {
			return c < 0
		}
		return bytes.Compare(refs[i].Object[:], refs[j].Object[:]) < 0
	})
}
