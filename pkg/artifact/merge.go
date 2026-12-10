package artifact

import (
	"bytes"
	"maps"
	"slices"

	"github.com/enbu-net/enbu/pkg/dotenv"
	"github.com/enbu-net/enbu/pkg/merge"
)

// MergeCandidate carries the change in an authenticated live version.
type MergeCandidate struct {
	Version Version
	Change  *Change
}

// PreviewMerge proposes a resolution only for the two direct successors of a
// known base. The caller loads the base and candidates by version, and persists
// this new change only after approval. Later arrivals remain live.
func PreviewMerge(base Version, value *Artifact, candidates []MergeCandidate) (*Change, bool) {
	if value == nil || len(candidates) != 2 || !value.valid() {
		return nil, false
	}
	for i := range candidates {
		c := &candidates[i]
		if c.Change == nil || c.Version.Artifact != base.Artifact || c.Change.Artifact != base.Artifact || c.Change.Value == nil || !c.Change.Value.valid() {
			return nil, false
		}
		if len(c.Change.Observed) != 1 || c.Change.Observed[0] != base || c.Version == base {
			return nil, false
		}
	}
	l, r := candidates[0], candidates[1]
	if l.Version == r.Version {
		return nil, false
	}
	merged := new(Artifact)
	var ok bool
	merged.Metadata, ok = mergeMetadata(&value.Metadata, &l.Change.Value.Metadata, &r.Change.Value.Metadata)
	if !ok {
		return nil, false
	}
	merged.Material, ok = mergeMaterial(value, l.Change.Value, r.Change.Value)
	if !ok || !merged.valid() {
		return nil, false
	}
	observed := []Version{l.Version, r.Version}
	if bytes.Compare(observed[0].Commit[:], observed[1].Commit[:]) > 0 {
		observed[0], observed[1] = observed[1], observed[0]
	}
	return &Change{Artifact: base.Artifact, Observed: observed, Value: merged}, true
}

func pick[T any](base, left, right T, equal func(T, T) bool) (T, bool) {
	if equal(base, left) {
		return right, true
	}
	if equal(base, right) || equal(left, right) {
		return left, true
	}
	return base, false
}
func sameString(a, b string) bool { return a == b }

func mergeMetadata(base, left, right *Metadata) (Metadata, bool) {
	name, n := pick(base.Name, left.Name, right.Name, sameString)
	media, t := pick(base.MediaType, left.MediaType, right.MediaType, sameString)
	mode, m := pick(base.Mode, left.Mode, right.Mode, sameString)
	tags, g := pick(base.Tags, left.Tags, right.Tags, slices.Equal)
	notes, a := pick(base.Annotations, left.Annotations, right.Annotations, maps.Equal)
	return Metadata{Name: name, MediaType: media, Mode: mode, Tags: slices.Clone(tags), Annotations: maps.Clone(notes)}, n && t && m && g && a
}

func sameMaterial(a, b Material) bool {
	if a.Blob != nil && b.Blob != nil {
		return *a.Blob == *b.Blob
	}
	return a.Inline != nil && b.Inline != nil && bytes.Equal(*a.Inline, *b.Inline)
}

func mergeMaterial(base, left, right *Artifact) (Material, bool) {
	if left.Metadata.Mode != right.Metadata.Mode {
		return Material{}, false
	}
	m, ok := pick(base.Material, left.Material, right.Material, sameMaterial)
	if ok {
		return m, true
	}
	if base.Metadata.Mode != left.Metadata.Mode || base.Material.Inline == nil || left.Material.Inline == nil || right.Material.Inline == nil {
		return Material{}, false
	}
	b, l, r := *base.Material.Inline, *left.Material.Inline, *right.Material.Inline
	var data []byte
	switch base.Metadata.Mode {
	case Text:
		text, merged := merge.Text(string(b), string(l), string(r))
		data, ok = []byte(text), merged
	case Dotenv:
		data, ok = dotenv.MergeExact(b, l, r)
	}
	return Material{Inline: &data}, ok
}
