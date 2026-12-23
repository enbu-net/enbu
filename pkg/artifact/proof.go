package artifact

import (
	"crypto/sha512"
	"encoding/binary"
	"errors"
	"maps"
	"slices"
)

var ErrIncompleteCut = errors.New("checkpoint changed the edits or dependencies of an accepted commit")

// Proof pins the full causal shape of an accepted atomic change. Values are
// already bound by the Commit digest. A cut must preserve every edit and edge.
type Proof struct {
	Commit Digest `json:"commit"`
	Shape  Digest `json:"shape"`
}

func (r *Register) Proofs() []Proof {
	groups := make(map[Digest][]ID, len(r.applied))
	for v := range r.observed {
		groups[v.Commit] = append(groups[v.Commit], v.Artifact)
	}
	out := make([]Proof, 0, len(groups))
	for _, id := range slices.SortedFunc(maps.Keys(groups), CompareDigest) {
		artifacts := groups[id]
		slices.SortFunc(artifacts, func(a, b ID) int { return slices.Compare(a[:], b[:]) })
		hash := sha512.New384()
		origins := r.origins[id]
		hash.Write(binary.BigEndian.AppendUint64(nil, uint64(len(origins))))
		for _, origin := range origins {
			hash.Write(origin[:])
		}
		for _, a := range artifacts {
			hash.Write(a[:])
			parents := r.observed[Version{Commit: id, Artifact: a}]
			hash.Write(binary.BigEndian.AppendUint64(nil, uint64(len(parents))))
			for _, parent := range parents {
				hash.Write(parent.Commit[:])
			}
		}
		out = append(out, Proof{Commit: id, Shape: Digest(hash.Sum(nil))})
	}
	return out
}

// Imported reports whether a replacement has already been accepted, even
// when it is no longer live or the original Commit has been retired.
func (r *Register) Imported(old Digest) bool {
	for _, origins := range r.origins {
		if slices.Contains(origins, old) {
			return true
		}
	}
	return false
}

func (r *Register) ResolveParent(v Version) (Version, error) {
	if r.Known(v) {
		return v, nil
	}
	var found Version
	for id, origins := range r.origins {
		if !slices.Contains(origins, v.Commit) {
			continue
		}
		candidate := Version{Commit: id, Artifact: v.Artifact}
		if !r.Known(candidate) {
			continue
		}
		if found != (Version{}) {
			return Version{}, ErrDependency
		}
		found = candidate
	}
	if found == (Version{}) {
		return Version{}, ErrDependency
	}
	return found, nil
}

// CheckCoverage compares entire Commits. The caller must archive every absent
// Commit before replacing its pin, even if a later import exists.
func CheckCoverage(before, after []Proof) ([]Digest, error) {
	known := make(map[Digest]Digest, len(after))
	for _, p := range after {
		known[p.Commit] = p.Shape
	}
	var missing []Digest
	for _, p := range before {
		shape, ok := known[p.Commit]
		if !ok {
			missing = append(missing, p.Commit)
			continue
		}
		if shape != p.Shape {
			return nil, ErrIncompleteCut
		}
	}
	return missing, nil
}

// ImportedCommit returns only an unambiguous, verified replacement.
func (r *Register) ImportedCommit(old Digest) (Digest, bool) {
	var found Digest
	for id, origins := range r.origins {
		if !slices.Contains(origins, old) {
			continue
		}
		if found != (Digest{}) {
			return Digest{}, false
		}
		found = id
	}
	return found, found != (Digest{})
}
