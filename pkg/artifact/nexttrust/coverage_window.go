package nexttrust

import (
	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
)

// UnauthenticatedCoverageDelta binds the exact opaque Coverage Pack's
// object reference and header to its checked cut Anchor, and separately
// validates supplied plaintext shape. It does not prove authenticated
// decryption or that the Authority correctly applied/certified edits.
type UnauthenticatedCoverageDelta struct {
	cut   *AnchorProof
	delta *nextwire.CoverageDelta
}

func (d *UnauthenticatedCoverageDelta) valid() bool {
	return d != nil && d.cut.valid() && d.delta != nil
}
func CheckSuppliedCoverageDelta(cut *AnchorProof, pack, plaintext []byte, maxPackBytes int, budget nextwire.PayloadBudget) (*UnauthenticatedCoverageDelta, error) {
	if !cut.valid() {
		return nil, artifact.ErrInvalid
	}
	if len(pack) > maxPackBytes {
		return nil, nextwire.ErrPayloadBudget
	}
	if _, err := checkExactPack(cut, cut.body.Coverage, nextwire.Coverage, pack, maxPackBytes); err != nil {
		return nil, err
	}
	delta, err := nextwire.DecodeCoverageDelta(plaintext, budget)
	if err != nil {
		return nil, err
	}
	return &UnauthenticatedCoverageDelta{cut: cut, delta: delta}, nil
}

// SameTermCoverageWindow checks a complete retained signed Anchor suffix
// (one verified previous link per retained record) within the pinned term.
// It stores only the current horizon window, not accumulated receipts.
// Cross-term horizon ancestry requires a separate handover proof.
type SameTermCoverageWindow struct {
	pin        *AnchorProof
	horizon    *AnchorProof
	positions  map[uint64]*AnchorProof
	successors map[nextwire.StatementID]*AnchorProof
}

func (w *SameTermCoverageWindow) valid() bool {
	return w != nil && w.pin.valid() && w.horizon.valid() && w.positions != nil && w.successors != nil
}

// CheckSameTermCoverageWindow accepts a contiguous path newest-to-oldest,
// from the exact pinned Anchor through its named horizon (nil means pin
// itself). The caller's per-pass record budget is not a retention rule;
// an incomplete/budget-limited suffix cannot establish completeness or
// negative Coverage. Each link is checked by exact referenced object.
func CheckSameTermCoverageWindow(pin *AnchorProof, path []*AnchorProof, maxRecords int) (*SameTermCoverageWindow, error) {
	if len(path) > maxRecords {
		return nil, nextwire.ErrPayloadBudget
	}
	if !pin.valid() || len(path) == 0 || !path[0].valid() || path[0].ref != pin.ref {
		return nil, ErrLink
	}
	horizonRef := pin.ref
	if pin.body.Horizon != nil {
		horizonRef = *pin.body.Horizon
	}
	last := path[len(path)-1]
	if !last.valid() || last.ref != horizonRef {
		return nil, ErrReference
	}
	w := &SameTermCoverageWindow{pin: pin, horizon: last, positions: make(map[uint64]*AnchorProof, len(path)), successors: make(map[nextwire.StatementID]*AnchorProof, len(path))}
	for i, a := range path {
		if !sameTerm(pin, a) {
			return nil, ErrHandoverUnsupported
		}
		w.positions[a.body.Seq] = a
		if i+1 == len(path) {
			break
		}
		older := path[i+1]
		if !sameTerm(a, older) || a.body.Seq == 0 || older.body.Seq != a.body.Seq-1 {
			return nil, ErrLink
		}
		if a.body.Previous == nil || *a.body.Previous != older.ref {
			return nil, ErrReference
		}
		w.successors[older.ref.Statement] = a
	}
	return w, nil
}

type CoverageObservation uint8

const (
	CoverageUnknown CoverageObservation = iota
	CoveragePendingCurrentAnchor
	CoverageForkObserved
	CoverageAwaitingPayload
	CoverageListedInSuppliedSuccessor
	CoverageNotListedInSuppliedSuccessor
)

// ObserveSuppliedCoverage classifies the candidate statement against the
// checked same-term retained window and supplied unbound delta. An older
// or different-term Anchor absent from that window is unknown, not void
// or definitely uncovered. A fork is established only by two checked
// distinct statements at one retained position. A covered/not-listed
// result is observation of supplied plaintext only, not authenticated
// acceptance, pruning or an auto-import decision.
func ObserveSuppliedCoverage(w *SameTermCoverageWindow, madeUnder *AnchorProof, id nextwire.StatementID, delta *UnauthenticatedCoverageDelta) (CoverageObservation, error) {
	if !w.valid() || !madeUnder.valid() {
		return CoverageUnknown, artifact.ErrInvalid
	}
	if !sameTerm(w.pin, madeUnder) {
		return CoverageUnknown, nil
	}
	if known := w.positions[madeUnder.body.Seq]; known != nil && known.ref.Statement != madeUnder.ref.Statement {
		return CoverageForkObserved, nil
	}
	if madeUnder.ref.Statement == w.pin.ref.Statement {
		return CoveragePendingCurrentAnchor, nil
	}
	cut := w.successors[madeUnder.ref.Statement]
	// The horizon may still hold the delta for its immediately previous
	// Anchor, even though that predecessor is not itself retained. Only
	// its exact supplied verified object proves the boundary link here.
	if cut == nil && w.horizon.body.Previous != nil && *w.horizon.body.Previous == madeUnder.ref && w.horizon.body.Seq > 0 && madeUnder.body.Seq == w.horizon.body.Seq-1 {
		cut = w.horizon
	}
	if cut == nil {
		return CoverageUnknown, nil
	}
	if delta == nil {
		return CoverageAwaitingPayload, nil
	}
	if !delta.valid() || delta.cut.ref != cut.ref {
		return CoverageUnknown, ErrReference
	}
	if delta.delta.ContainsCovered(id) {
		return CoverageListedInSuppliedSuccessor, nil
	}
	return CoverageNotListedInSuppliedSuccessor, nil
}

// ObserveHandledInSuppliedCut checks the supplied late-source handles set
// of one exact cut in the retained window. A negative result is only this
// cut's observation, never proof a source was not handled elsewhere.
func ObserveHandledInSuppliedCut(w *SameTermCoverageWindow, delta *UnauthenticatedCoverageDelta, id nextwire.StatementID) (bool, error) {
	if !w.valid() || !delta.valid() {
		return false, artifact.ErrInvalid
	}
	cut := w.positions[delta.cut.body.Seq]
	if cut == nil || cut.ref != delta.cut.ref {
		return false, ErrReference
	}
	return delta.delta.ContainsHandled(id), nil
}
