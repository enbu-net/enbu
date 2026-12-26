package nexttrust

import (
	"bytes"
	"math"
	"slices"
	"sort"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
)

// SuppliedHandlesClosure is a bounded Authority-side comparison of the
// supplied replay-applied roots and explicitly supplied stored records.
// It does not certify a real cut or authorize deleting a source. Missing
// exact links and ambiguous/cyclic origin claims are reported separately.
type SuppliedHandlesClosure struct {
	anchor     *AnchorProof
	certified  []nextwire.StatementID
	covered    []nextwire.StatementID
	missing    []nextwire.RecordRef
	unresolved []nextwire.StatementID
}

func (c *SuppliedHandlesClosure) valid() bool {
	return c != nil && c.anchor.valid() && c.certified != nil && c.covered != nil && c.missing != nil && c.unresolved != nil
}
func (c *SuppliedHandlesClosure) CertifiedSupplied() []nextwire.StatementID {
	if !c.valid() {
		return nil
	}
	return append([]nextwire.StatementID{}, c.certified...)
}
func (c *SuppliedHandlesClosure) MissingExactOrigins() []nextwire.RecordRef {
	if !c.valid() {
		return nil
	}
	return append([]nextwire.RecordRef{}, c.missing...)
}
func (c *SuppliedHandlesClosure) UnresolvedStatements() []nextwire.StatementID {
	if !c.valid() {
		return nil
	}
	return append([]nextwire.StatementID{}, c.unresolved...)
}

type handlesWork struct {
	anchor      *AnchorProof
	byRef       map[nextwire.RecordRef]*SuppliedCommitEvidence
	byStatement map[nextwire.StatementID]*SuppliedCommitEvidence
	pool        map[nextwire.StatementID]bool
	groups      map[nextwire.RecordRef][]*SuppliedCommitEvidence
	cycles      map[nextwire.StatementID]bool
	reached     map[nextwire.StatementID]bool
	certified   map[nextwire.StatementID]bool
	missing     map[nextwire.RecordRef]bool
	unresolved  map[nextwire.StatementID]bool
	queue       []*SuppliedCommitEvidence
	budget      *carryWorkBudget
}

// ComputeSuppliedHandles derives the transitive candidate source/identical
// import closure from explicitly supplied replay roots and stored pool.
// Deduplicate by statement while retaining every exact valid envelope
// reference; no source lookup outside these inputs. Direct origin cycles
// are unresolved, not silently retired. Equality edges are ordinary
// equivalence relations, never used to manufacture a root. On any work
// budget failure, return no partial handles result. This is not proof
// of all network records, authorized imports or a valid deletion plan.
func ComputeSuppliedHandles(replay *SuppliedReplayResult, stored []*SuppliedCommitEvidence, budget CarryBudget) (*SuppliedHandlesClosure, error) {
	if !replay.valid() {
		return nil, artifact.ErrInvalid
	}
	if budget.MaxRecords < 0 || len(replay.appliedCommits) > budget.MaxRecords || len(stored) > budget.MaxRecords-len(replay.appliedCommits) || budget.MaxComparisons < 0 || budget.MaxItems < 0 || budget.MaxBytes < 0 {
		return nil, nextwire.ErrPayloadBudget
	}
	w := &handlesWork{anchor: replay.anchor, byRef: make(map[nextwire.RecordRef]*SuppliedCommitEvidence), byStatement: make(map[nextwire.StatementID]*SuppliedCommitEvidence), pool: make(map[nextwire.StatementID]bool), groups: make(map[nextwire.RecordRef][]*SuppliedCommitEvidence), cycles: make(map[nextwire.StatementID]bool), reached: make(map[nextwire.StatementID]bool), certified: make(map[nextwire.StatementID]bool), missing: make(map[nextwire.RecordRef]bool), unresolved: make(map[nextwire.StatementID]bool), budget: newCarryBudget(budget)}
	for _, r := range replay.appliedCommits {
		if err := w.add(r); err != nil {
			return nil, err
		}
		w.reached[r.ref.Statement] = true
		w.queue = append(w.queue, r)
	}
	for _, s := range stored {
		if err := w.add(s); err != nil {
			return nil, err
		}
		if !w.reached[s.ref.Statement] {
			w.pool[s.ref.Statement] = true
		}
	}
	w.prepare()
	for len(w.queue) > 0 {
		c := w.queue[0]
		w.queue = w.queue[1:]
		if err := w.advance(c); err != nil {
			return nil, err
		}
	}
	out := w.result()
	out.covered = replay.AppliedStatements()
	return out, nil
}

func (w *handlesWork) add(c *SuppliedCommitEvidence) error {
	if !c.valid() {
		return artifact.ErrInvalid
	}
	if c.anchor.body.Workspace != w.anchor.body.Workspace || c.anchor.body.Scope != w.anchor.body.Scope {
		return ErrLink
	}
	id := c.ref.Statement
	if earlier := w.byStatement[id]; earlier != nil {
		if earlier.plaintextDigest != c.plaintextDigest {
			return ErrConflictingSuppliedPlaintext
		}
		// Stable representative independent of caller order; exact aliases
		// still remain in byRef for directly named source verification.
		if bytes.Compare(earlier.ref.Object[:], c.ref.Object[:]) < 0 {
			w.byRef[c.ref] = c
			return nil
		}
	}
	w.byStatement[id] = c
	w.byRef[c.ref] = c
	return nil
}

func (w *handlesWork) prepare() {
	for id := range w.pool {
		c := w.byStatement[id]
		if o := c.changes.Origin; o != nil && !o.Reviewed {
			w.groups[o.Commit] = append(w.groups[o.Commit], c)
		}
	}
	for k := range w.groups {
		g := w.groups[k]
		sort.Slice(g, func(i, j int) bool { return bytes.Compare(g[i].ref.Statement[:], g[j].ref.Statement[:]) < 0 })
	}
	w.findOriginCycles()
}

func (w *handlesWork) findOriginCycles() {
	// Origin links have out-degree at most one. Detect cycles with a
	// bounded iterative path, no recursion/stack expansion on bad data.
	// Identical-import equivalence edges are not origin links.
	color := make(map[nextwire.StatementID]uint8, len(w.byStatement))
	for id := range w.byStatement {
		if color[id] != 0 {
			continue
		}
		var path []nextwire.StatementID
		cur := w.byStatement[id]
		for cur != nil && color[cur.ref.Statement] == 0 {
			color[cur.ref.Statement] = 1
			path = append(path, cur.ref.Statement)
			o := cur.changes.Origin
			if o == nil {
				cur = nil
			} else {
				cur = w.byRef[o.Commit]
			}
		}
		if cur != nil && color[cur.ref.Statement] == 1 {
			for _, id := range slices.Backward(path) {
				w.cycles[id] = true
				if id == cur.ref.Statement {
					break
				}
			}
		}
		for _, v := range path {
			color[v] = 2
		}
	}
}

func (w *handlesWork) markCycle(c *SuppliedCommitEvidence) {
	for c != nil && w.cycles[c.ref.Statement] && !w.unresolved[c.ref.Statement] {
		w.unresolved[c.ref.Statement] = true
		if c.changes.Origin == nil {
			return
		}
		c = w.byRef[c.changes.Origin.Commit]
	}
}

func (w *handlesWork) discover(c *SuppliedCommitEvidence) {
	id := c.ref.Statement
	if w.cycles[id] {
		w.markCycle(c)
		return
	}
	if w.reached[id] || !w.pool[id] {
		return
	}
	w.reached[id] = true
	w.certified[id] = true
	w.queue = append(w.queue, c)
}

func (w *handlesWork) advance(c *SuppliedCommitEvidence) error {
	if w.cycles[c.ref.Statement] {
		w.markCycle(c)
		return nil
	}
	o := c.changes.Origin
	if o == nil {
		return nil
	}
	if source := w.byRef[o.Commit]; source == nil {
		w.missing[o.Commit] = true
	} else {
		if w.cycles[source.ref.Statement] {
			w.markCycle(source)
			return nil
		}
		relation, err := compareCarry(c, source, w.budget)
		if err != nil {
			return err
		}
		switch relation {
		case CarryFaithfulSupplied, CarryReviewedSupplied:
			w.discover(source)
		case CarryUnresolved:
			w.unresolved[source.ref.Statement] = true
		default:
		}
	}
	if o.Reviewed {
		return nil
	}
	for _, other := range w.groups[o.Commit] {
		if w.reached[other.ref.Statement] {
			continue
		}
		relation, err := compareIdentical(c, other, w.budget)
		if err != nil {
			return err
		}
		if relation == CarryIdenticalSupplied {
			w.discover(other)
		}
	}
	return nil
}

func (w *handlesWork) result() *SuppliedHandlesClosure {
	r := &SuppliedHandlesClosure{anchor: w.anchor, certified: make([]nextwire.StatementID, 0, len(w.certified)), missing: make([]nextwire.RecordRef, 0, len(w.missing)), unresolved: make([]nextwire.StatementID, 0, len(w.unresolved))}
	for v := range w.certified {
		r.certified = append(r.certified, v)
	}
	for v := range w.missing {
		r.missing = append(r.missing, v)
	}
	for v := range w.unresolved {
		r.unresolved = append(r.unresolved, v)
	}
	sort.Slice(r.certified, func(i, j int) bool { return bytes.Compare(r.certified[i][:], r.certified[j][:]) < 0 })
	sort.Slice(r.unresolved, func(i, j int) bool { return bytes.Compare(r.unresolved[i][:], r.unresolved[j][:]) < 0 })
	sort.Slice(r.missing, func(i, j int) bool {
		if cmp := bytes.Compare(r.missing[i].Statement[:], r.missing[j].Statement[:]); cmp != 0 {
			return cmp < 0
		}
		return bytes.Compare(r.missing[i].Object[:], r.missing[j].Object[:]) < 0
	})
	return r
}

type HandlesObservation uint8

const (
	HandlesUnknown HandlesObservation = iota
	HandlesMatchesSupplied
	HandlesDifferentSupplied
	HandlesDifferentCoverageSet
	HandlesIncompleteEvidence
)

// ObserveSuppliedHandlesSet compares one exact successor's supplied
// Handles list. Missing origin refs or unresolved/cyclic statements make
// the comparison incomplete, even if the current subset equals the list.
// Equality is not network completeness, authorized pruning or verified
// source retirement.
func ObserveSuppliedHandlesSet(closure *SuppliedHandlesClosure, cut *AnchorProof, delta *UnauthenticatedCoverageDelta) (HandlesObservation, error) {
	if !closure.valid() || !cut.valid() || !delta.valid() {
		return HandlesUnknown, artifact.ErrInvalid
	}
	if delta.cut.ref != cut.ref || cut.body.Previous == nil || *cut.body.Previous != closure.anchor.ref {
		return HandlesUnknown, ErrReference
	}
	if !sameTerm(closure.anchor, cut) || closure.anchor.body.Seq == math.MaxUint64 || cut.body.Seq != closure.anchor.body.Seq+1 {
		return HandlesUnknown, ErrLink
	}
	if !slices.Equal(closure.covered, delta.delta.Covered) {
		return HandlesDifferentCoverageSet, nil
	}
	if len(closure.missing) > 0 || len(closure.unresolved) > 0 {
		return HandlesIncompleteEvidence, nil
	}
	if slices.Equal(closure.certified, delta.delta.Handles) {
		return HandlesMatchesSupplied, nil
	}
	return HandlesDifferentSupplied, nil
}
