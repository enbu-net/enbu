package artifact

import (
	"math"
	"slices"

	"github.com/enbu-net/enbu/pkg/artifact/internal/causal"
)

// Replay applies a discovered batch in causal order. It removes duplicates,
// invalid Commits and their descendants from queue; remaining unapplied
// entries are genuinely pending and can be retried on a fresher listing.
func (r *Register) Replay(queue map[Digest]*Changes) error {
	return r.ReplayWithin(queue, math.MaxInt)
}

// ReplayWithin is Replay for a register that may hold at most limit
// receipts. A Commit whose versions would take the register past limit is
// removed from queue with its descendants, like an invalid one, so it is
// neither applied nor left pending. Writers check the limit before they
// publish; this keeps a writer that skips the check (an older client, a
// modified one or a leaked device) from growing the history past what a cut
// can carry. The batch is applied in one causal order with ties broken by
// digest, so devices that replay the same batch keep the same Commits.
func (r *Register) ReplayWithin(queue map[Digest]*Changes, limit int) error {
	parents := make(map[Digest][]Digest, len(queue))
	var invalid []Digest
	for id, c := range queue {
		if r.applied[id] {
			delete(queue, id)
			continue
		}
		refs, valid := r.replayParents(id, c, queue)
		if !valid {
			invalid = append(invalid, id)
			continue
		}
		parents[id] = refs
	}
	if len(invalid) != 0 {
		discardInvalid(queue, parents, invalid)
	}
	order, ok := causal.Order(parents, CompareDigest)
	if !ok {
		return ErrDependency
	}
	refused := make(map[Digest]bool)
	for _, id := range order {
		c := queue[id]
		if r.ReceiptCount()+len(c.Edits) > limit || slices.ContainsFunc(parents[id], func(p Digest) bool { return refused[p] }) {
			refused[id] = true
			delete(queue, id)
			continue
		}
		if err := r.applyValidated(id, c); err != nil {
			return err
		}
	}
	return nil
}

// A known Commit that never edited the named Artifact cannot be its parent.
// Check both the baseline and this batch, independent of discovery order.
func (r *Register) replayParents(id Digest, c *Changes, queue map[Digest]*Changes) ([]Digest, bool) {
	if c.validateCommit(id) != nil {
		return nil, false
	}
	var refs []Digest
	for i := range c.Edits {
		for _, v := range c.Edits[i].Observed {
			if r.known[v] {
				continue
			}
			if r.applied[v.Commit] || !queue[v.Commit].mayContain(v.Artifact) {
				return nil, false
			}
			refs = append(refs, v.Commit)
		}
	}
	return refs, true
}

// Missing parents are pending. A malformed parent is discarded separately,
// together with all its descendants, even if its edits are not sorted.
func (c *Changes) mayContain(id ID) bool {
	if c == nil {
		return true
	}
	_, ok := slices.BinarySearchFunc(c.Edits, id, func(e Change, target ID) int {
		return slices.Compare(e.Artifact[:], target[:])
	})
	return ok
}

// Build the reverse index only when a record is invalid. Descendants of a
// rejected Commit cannot become valid by waiting for another storage page.
func discardInvalid(queue map[Digest]*Changes, parents map[Digest][]Digest, invalid []Digest) {
	children := make(map[Digest][]Digest)
	for id, refs := range parents {
		for _, ref := range refs {
			children[ref] = append(children[ref], id)
		}
	}
	for len(invalid) != 0 {
		id := invalid[0]
		invalid = invalid[1:]
		if _, ok := queue[id]; ok {
			delete(queue, id)
			delete(parents, id)
			invalid = append(invalid, children[id]...)
		}
	}
}
