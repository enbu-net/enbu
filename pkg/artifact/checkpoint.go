package artifact

import (
	"bytes"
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
	next, err := replayReceipts(receipts)
	if err != nil {
		return err
	}
	for v := range r.known {
		if !next.known[v] {
			return ErrDependency
		}
	}
	count := 0
	for _, heads := range next.live {
		count += len(heads)
	}
	if count != len(candidates) {
		return ErrInvalid
	}
	seen := make(map[Version]bool, len(candidates))
	for i := range candidates {
		c := &candidates[i]
		if seen[c.Version] || !next.live[c.Version.Artifact][c.Version.Commit] || c.Value != nil && !c.Value.valid() {
			return ErrInvalid
		}
		seen[c.Version] = true
	}
	*r = next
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
		if err := out.ApplyVerified(id, &Changes{Kind: "changes", Edits: g.edits}); err != nil {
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
