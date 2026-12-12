package artifact

import "github.com/enbu-net/enbu/pkg/artifact/internal/causal"

// replay reduces verified, per-artifact observations to commit dependencies.
// A known commit that never changed the named artifact cannot be a parent.
func (r *Register) Replay(queue map[Digest]*Changes) error {
	parents := make(map[Digest][]Digest, len(queue))
	for id, c := range queue {
		var refs []Digest
		for i := range c.Edits {
			for _, v := range c.Edits[i].Observed {
				if r.known[v] {
					continue
				}
				if r.applied[v.Commit] {
					return ErrInvalid
				}
				refs = append(refs, v.Commit)
			}
		}
		parents[id] = refs
	}
	order, ok := causal.Order(parents, CompareDigest)
	if !ok {
		return ErrDependency
	}
	for _, id := range order {
		if err := r.ApplyVerified(id, queue[id]); err != nil {
			return err
		}
	}
	return nil
}
