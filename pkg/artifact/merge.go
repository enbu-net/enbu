package artifact

import (
	"bytes"
	"maps"
	"slices"
	"strings"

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
	change, ok := previewMerge(base, value, candidates, mergeMaterial)
	if !ok || !change.Value.Valid() {
		return nil, false
	}
	return change, true
}

type materialMerge func(base, left, right *Artifact) (Material, bool)

func previewMerge(base Version, value *Artifact, candidates []MergeCandidate, combine materialMerge) (*Change, bool) {
	if value == nil || len(candidates) != 2 || !value.Valid() {
		return nil, false
	}
	for i := range candidates {
		c := &candidates[i]
		if c.Change == nil || c.Version.Artifact != base.Artifact || c.Change.Artifact != base.Artifact || c.Change.Value == nil || !c.Change.Value.Valid() {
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
	if bytes.Compare(l.Version.Commit[:], r.Version.Commit[:]) > 0 {
		l, r = r, l
	}
	merged := new(Artifact)
	var ok bool
	merged.Metadata, ok = mergeMetadata(&value.Metadata, &l.Change.Value.Metadata, &r.Change.Value.Metadata)
	if !ok {
		return nil, false
	}
	merged.Material, ok = combine(value, l.Change.Value, r.Change.Value)
	if !ok {
		return nil, false
	}
	observed := []Version{l.Version, r.Version}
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
	tags, _ := mergeMap(tagSet(base.Tags), tagSet(left.Tags), tagSet(right.Tags))
	notes, a := mergeMap(base.Annotations, left.Annotations, right.Annotations)
	return Metadata{Name: name, MediaType: media, Mode: mode, Tags: append([]string{}, slices.Sorted(maps.Keys(tags))...), Annotations: notes}, n && t && m && a
}

func tagSet(tags []string) map[string]struct{} {
	set := make(map[string]struct{}, len(tags))
	for _, tag := range tags {
		set[tag] = struct{}{}
	}
	return set
}

type optional[T comparable] struct {
	value   T
	present bool
}

func mergeMap[T comparable](base, left, right map[string]T) (map[string]T, bool) {
	keys := make(map[string]bool, len(base))
	for _, m := range []map[string]T{base, left, right} {
		for k := range m {
			keys[k] = true
		}
	}
	result := make(map[string]T, len(keys))
	for k := range keys {
		b, bp := base[k]
		l, lp := left[k]
		r, rp := right[k]
		v, ok := pick(optional[T]{b, bp}, optional[T]{l, lp}, optional[T]{r, rp}, func(a, b optional[T]) bool { return a == b })
		if !ok {
			return nil, false
		}
		if v.present {
			result[k] = v.value
		}
	}
	return result, true
}

func sameMaterial(a, b Material) bool {
	return a.Identity() == b.Identity()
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
	data, ok := MergeBytes(base.Metadata.Mode, *base.Material.Inline, *left.Material.Inline, *right.Material.Inline)
	return Material{Inline: &data}, ok
}

// MaxMergeBytes bounds automatic structured merges independently of encoding.
// A larger artifact remains available for explicit resolution.
const MaxMergeBytes = 1 << 20

// MergeBytes derives a view from verified plaintext after the caller checks the
// common base and modes. Callers may load either representation.
func MergeBytes(mode string, base, left, right []byte) ([]byte, bool) {
	if data, ok := pick(base, left, right, bytes.Equal); ok {
		return slices.Clone(data), true
	}
	for _, b := range [][]byte{base, left, right} {
		if len(b) > MaxMergeBytes || bytes.IndexByte(b, 0) >= 0 {
			return nil, false
		}
	}
	switch mode {
	case Text:
		if strings.Count(string(base), "\n") > 20000 || strings.Count(string(left), "\n") > 20000 || strings.Count(string(right), "\n") > 20000 {
			return nil, false
		}
		merged, ok := merge.Text(string(base), string(left), string(right))
		return []byte(merged), ok
	case Dotenv:
		return dotenv.MergeExact(base, left, right)
	default:
		return nil, false
	}
}
