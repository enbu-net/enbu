package artifact

import (
	"bytes"
	"maps"
	"slices"
)

// Receipt authenticates one edit's causal references after its material has
// been retired. A Commit may have several receipts, one per Artifact.
type Receipt struct {
	Version  Version
	Observed []Version
}

type Candidate struct {
	_       struct{} `cbor:",toarray"`
	Version Version
	Value   *Artifact
}

// RestoreBaseline replaces a scope's register only after replaying authenticated
// receipts, checking the live candidate set and accounting for the local pin.
// Its caller verifies the checkpoint authority, pages and material before
// installing the result in the same local transaction as the new epoch.
func (r *Register) RestoreBaseline(receipts []Receipt, candidates []Candidate) error {
	next, recovery, err := r.PlanBaseline(receipts, candidates)
	if err != nil {
		return err
	}
	if len(recovery) != 0 {
		return ErrDependency
	}
	*r = *next
	return nil
}

// PlanBaseline computes the next register and which entire pinned Commits
// fall outside the cut. It does not mutate the current register. The caller
// verifies and durably saves all listed Commits and their material for recovery
// before atomically installing the returned register and epoch.
func (r *Register) PlanBaseline(receipts []Receipt, candidates []Candidate) (*Register, []Digest, error) {
	next, err := replayReceipts(receipts)
	if err != nil {
		return nil, nil, err
	}
	if err := next.checkCandidates(candidates); err != nil {
		return nil, nil, err
	}
	pending := make(map[Digest]bool)
	for v := range r.known {
		if next.known[v] {
			continue
		}
		if next.applied[v.Commit] {
			return nil, nil, ErrInvalid
		}
		pending[v.Commit] = true
	}
	for v := range next.known {
		if r.applied[v.Commit] && !r.known[v] {
			return nil, nil, ErrInvalid
		}
	}
	recovery := slices.SortedFunc(maps.Keys(pending), func(a, b Digest) int { return bytes.Compare(a[:], b[:]) })
	return &next, recovery, nil
}

func (r *Register) checkCandidates(candidates []Candidate) error {
	count := 0
	for _, heads := range r.live {
		count += len(heads)
	}
	if count != len(candidates) {
		return ErrInvalid
	}
	seen := make(map[Version]bool, len(candidates))
	for i := range candidates {
		c := &candidates[i]
		if seen[c.Version] || !r.live[c.Version.Artifact][c.Version.Commit] || c.Value != nil && !c.Value.valid() {
			return ErrInvalid
		}
		seen[c.Version] = true
	}
	return nil
}

type receiptGroup struct {
	edits      []Change
	dependents []Digest
	waiting    int
}

// Topological replay also rejects cycles spanning different Artifacts of
// atomic Commits. Each edge contributes one increment and one decrement.
func replayReceipts(receipts []Receipt) (Register, error) {
	groups := map[Digest]*receiptGroup{}
	for i := range receipts {
		c := receipts[i].Version.Commit
		if groups[c] == nil {
			groups[c] = new(receiptGroup)
		}
		g := groups[c]
		g.edits = append(g.edits, Change{Artifact: receipts[i].Version.Artifact, Observed: receipts[i].Observed})
	}
	var ready []Digest
	for id, g := range groups {
		slices.SortFunc(g.edits, func(a, b Change) int { return bytes.Compare(a.Artifact[:], b.Artifact[:]) })
		for i := range g.edits {
			for _, v := range g.edits[i].Observed {
				parent := groups[v.Commit]
				if parent == nil {
					return Register{}, ErrDependency
				}
				parent.dependents = append(parent.dependents, id)
				g.waiting++
			}
		}
		if g.waiting == 0 {
			ready = append(ready, id)
		}
	}
	var out Register
	for len(ready) > 0 {
		id := ready[len(ready)-1]
		ready = ready[:len(ready)-1]
		g := groups[id]
		if err := out.ApplyVerified(id, &Changes{Kind: changesKind, Edits: g.edits}); err != nil {
			return Register{}, err
		}
		for _, dependent := range g.dependents {
			next := groups[dependent]
			next.waiting--
			if next.waiting == 0 {
				ready = append(ready, dependent)
			}
		}
	}
	if len(out.applied) != len(groups) {
		return Register{}, ErrDependency
	}
	return out, nil
}
