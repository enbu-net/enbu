package artifact

import (
	"bytes"
	"maps"
	"slices"
)

// Receipt authenticates one edit's causal references after its material has
// been retired. A Commit may have several receipts, one per Artifact.
type Receipt struct {
	_ struct{} `cbor:",toarray"`

	Version  Version
	Observed []Version
	Origins  []Digest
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
	next, err := ReplayReceipts(receipts)
	if err != nil {
		return nil, nil, err
	}
	if err := next.checkCandidates(candidates); err != nil {
		return nil, nil, err
	}
	pending := make(map[Digest]bool)
	for v, observed := range r.observed {
		if nextObserved, known := next.observed[v]; known {
			if !slices.Equal(observed, nextObserved) || !slices.Equal(r.origins[v.Commit], next.origins[v.Commit]) {
				return nil, nil, ErrInvalid
			}
			continue
		}
		if next.applied[v.Commit] {
			return nil, nil, ErrInvalid
		}
		pending[v.Commit] = true
	}
	for v := range next.observed {
		if r.applied[v.Commit] && !r.Known(v) {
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
		if seen[c.Version] || !r.live[c.Version.Artifact][c.Version.Commit] || c.Value != nil && !c.Value.Valid() {
			return ErrInvalid
		}
		seen[c.Version] = true
	}
	return nil
}

// ReplayReceipts restores complete Commits in causal order. Every edit of
// one Commit must authenticate the exact same recovery attempts.
func ReplayReceipts(receipts []Receipt) (Register, error) {
	queue := make(map[Digest]*Changes)
	for i := range receipts {
		item := &receipts[i]
		id := item.Version.Commit
		c := queue[id]
		if c == nil {
			c = &Changes{Kind: ChangesKind, Origins: item.Origins}
			queue[id] = c
		} else if !validOrigins(item.Origins) || !slices.Equal(c.Origins, item.Origins) {
			return Register{}, ErrInvalid
		}
		c.Edits = append(c.Edits, Change{Artifact: item.Version.Artifact, Observed: item.Observed})
	}
	for _, c := range queue {
		slices.SortFunc(c.Edits, func(a, b Change) int { return bytes.Compare(a.Artifact[:], b.Artifact[:]) })
	}
	// A checkpoint, unlike discovery, must be accepted as a whole.
	expected := len(queue)
	var out Register
	if err := out.Replay(queue); err != nil {
		return Register{}, err
	}
	if len(queue) != expected {
		return Register{}, ErrInvalid
	}
	if len(out.applied) != len(queue) {
		return Register{}, ErrDependency
	}
	return out, nil
}
