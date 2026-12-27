package artifact

import (
	"bytes"
	"errors"
	"iter"
	"maps"
	"slices"
)

var ErrDependency = errors.New("artifact change depends on an unapplied version")

// The first Artifact is stored inline: most Commits edit only one.
// Additional IDs are in the canonical order of the validated Changes.
type commitArtifacts struct {
	first ID
	rest  []ID
}

func (c commitArtifacts) ids() iter.Seq[ID] {
	return func(yield func(ID) bool) {
		if !yield(c.first) {
			return
		}
		for _, id := range c.rest {
			if !yield(id) {
				return
			}
		}
	}
}

func committedArtifacts(edits []Change) commitArtifacts {
	ids := commitArtifacts{first: edits[0].Artifact}
	if len(edits) > 1 {
		ids.rest = make([]ID, len(edits)-1)
		for i := range ids.rest {
			ids.rest[i] = edits[i+1].Artifact
		}
	}
	return ids
}

// Register indexes accepted version IDs for one workspace and scope. The owner
// serializes access and retains the immutable objects containing their values.
// A live tombstone has a version just like an edit.
type Register struct {
	applied  map[Digest]commitArtifacts
	origins  map[Digest][]Digest
	observed map[Version][]Version
	live     map[ID]map[Digest]bool
}

// ApplyVerified applies a whole Commit once. Its caller verifies the digest,
// signature, Control, scope, epoch and material dependencies before calling.
func (r *Register) ApplyVerified(commit Digest, changes *Changes) error {
	if r.Applied(commit) {
		return nil
	}
	if err := changes.validateCommit(commit); err != nil {
		return err
	}
	return r.applyValidated(commit, changes)
}

func (c *Changes) validateCommit(commit Digest) error {
	if c == nil || slices.Contains(c.Origins, commit) {
		return ErrInvalid
	}
	return c.Validate()
}

func (r *Register) applyValidated(commit Digest, changes *Changes) error {
	if err := r.CheckParents(changes.Edits); err != nil {
		return err
	}
	if r.applied == nil {
		r.applied = make(map[Digest]commitArtifacts)
		r.origins = make(map[Digest][]Digest)
		r.observed = make(map[Version][]Version)
		r.live = make(map[ID]map[Digest]bool)
	}
	for i := range changes.Edits {
		e := &changes.Edits[i]
		heads := r.live[e.Artifact]
		if heads == nil {
			heads = make(map[Digest]bool)
			r.live[e.Artifact] = heads
		}
		for _, parent := range e.Observed {
			delete(heads, parent.Commit)
		}
		heads[commit] = true
		v := Version{Commit: commit, Artifact: e.Artifact}
		r.observed[v] = slices.Clone(e.Observed)
	}
	if changes.Origins != nil {
		r.origins[commit] = slices.Clone(changes.Origins)
	}
	r.applied[commit] = committedArtifacts(changes.Edits)
	return nil
}

// Heads returns current version references in their canonical order.
func (r *Register) Heads(id ID) []Version {
	out := make([]Version, 0, len(r.live[id]))
	for d := range r.live[id] {
		out = append(out, Version{Commit: d, Artifact: id})
	}
	slices.SortFunc(out, func(a, b Version) int { return bytes.Compare(a.Commit[:], b.Commit[:]) })
	return out
}

// checkParents applies the same causal precondition before staging and
// before retrying the exact frozen edit. Concurrent heads may still exist.
func (r *Register) CheckParents(edits []Change) error {
	for i := range edits {
		for _, parent := range edits[i].Observed {
			if !r.Known(parent) {
				return ErrDependency
			}
		}
	}
	return nil
}

// An accepted version always has an observed entry, including genesis edits
// with an empty parent list. Keep one index for both lookups.
func (r *Register) Known(v Version) bool {
	_, ok := r.observed[v]
	return ok
}
func (r *Register) Applied(id Digest) bool {
	_, ok := r.applied[id]
	return ok
}
func (r *Register) Live(v Version) bool          { return r.live[v.Artifact][v.Commit] }
func (r *Register) Observed(v Version) []Version { return slices.Clone(r.observed[v]) }
func (r *Register) Commits() iter.Seq[Digest]    { return maps.Keys(r.applied) }
func (r *Register) IDs() []ID {
	return slices.SortedFunc(maps.Keys(r.live), func(a, b ID) int { return slices.Compare(a[:], b[:]) })
}

// ReceiptCount is len(Receipts()) without copying them.
func (r *Register) ReceiptCount() int { return len(r.observed) }

func (r *Register) Receipts() []Receipt {
	out := make([]Receipt, 0, len(r.observed))
	for v, parents := range r.observed {
		out = append(out, Receipt{Version: v, Observed: slices.Clone(parents), Origins: slices.Clone(r.origins[v.Commit])})
	}
	slices.SortFunc(out, func(a, b Receipt) int { return CompareVersions(a.Version, b.Version) })
	return out
}

// ReceiptsWithout is Receipts without the dropped Commits and every Commit
// that depends on one of them, so the rest still replays as a whole.
func (r *Register) ReceiptsWithout(drop map[Digest]bool) []Receipt {
	receipts := r.Receipts()
	if len(drop) == 0 {
		return receipts
	}
	children := make(map[Digest][]Digest)
	for i := range receipts {
		for _, parent := range receipts[i].Observed {
			children[parent.Commit] = append(children[parent.Commit], receipts[i].Version.Commit)
		}
	}
	gone := make(map[Digest]bool, len(drop))
	path := slices.Collect(maps.Keys(drop))
	for len(path) > 0 {
		id := path[len(path)-1]
		path = path[:len(path)-1]
		if !gone[id] {
			gone[id] = true
			path = append(path, children[id]...)
		}
	}
	return slices.DeleteFunc(receipts, func(v Receipt) bool { return gone[v.Version.Commit] })
}
