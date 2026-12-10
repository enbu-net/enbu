package artifact

import (
	"bytes"
	"errors"
	"slices"
)

var ErrDependency = errors.New("artifact change depends on an unapplied version")

// Register indexes accepted version IDs for one workspace and scope. The owner
// serializes access and retains the immutable objects containing their values.
// A live tombstone has a version just like an edit.
type Register struct {
	applied  map[Digest]bool
	known    map[Version]bool
	observed map[Version][]Version
	live     map[ID]map[Digest]bool
}

// ApplyVerified applies a whole Commit once. Its caller verifies the digest,
// signature, Control, scope, epoch and material dependencies before calling.
func (r *Register) ApplyVerified(commit Digest, changes *Changes) error {
	if r.applied[commit] {
		return nil
	}
	if changes == nil {
		return ErrInvalid
	}
	if err := changes.validate(); err != nil {
		return err
	}
	for i := range changes.Edits {
		for _, parent := range changes.Edits[i].Observed {
			if !r.known[parent] {
				return ErrDependency
			}
		}
	}
	if r.applied == nil {
		r.applied = make(map[Digest]bool)
		r.known = make(map[Version]bool)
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
		r.known[v] = true
		r.observed[v] = slices.Clone(e.Observed)
	}
	r.applied[commit] = true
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
