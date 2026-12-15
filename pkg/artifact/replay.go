package artifact

import (
	"slices"

	"github.com/enbu-net/enbu/pkg/artifact/internal/causal"
)

// Replay applies a discovered batch in causal order. It removes duplicates,
// invalid Commits and their descendants from queue; remaining unapplied
// entries are genuinely pending and can be retried on a fresher listing.
func (r *Register) Replay(queue map[Digest]*Changes) error {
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
	for _, id := range order {
		if err := r.applyValidated(id, queue[id]); err != nil {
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
