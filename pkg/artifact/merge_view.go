package artifact

import (
	"crypto/sha512"
)

// MergeView identifies the observed versions and derived material. Inline bytes
// may exceed the wire inline budget. Store such a result as a blob before
// constructing a publishing Change.
type MergeView struct {
	Observed []Version
	Metadata Metadata
	Material Material
}

// PreviewMergeView derives an unpersisted view from two direct successors.
// load obtains plaintext for a bounded external representation, and is called
// only when identical content or an unchanged side cannot resolve the merge.
func PreviewMergeView(base Version, value *Artifact, candidates []MergeCandidate, load func(*BlobReference) ([]byte, error)) (*MergeView, error) {
	var loadErr error
	c, ok := previewMerge(base, value, candidates, func(b, l, r *Artifact) (Material, bool) {
		material, ok, err := deriveMaterial(b, l, r, load)
		loadErr = err
		return material, ok
	})
	if !ok {
		return nil, loadErr
	}
	return &MergeView{Observed: c.Observed, Metadata: c.Value.Metadata, Material: c.Value.Material}, nil
}

func deriveMaterial(base, left, right *Artifact, load func(*BlobReference) ([]byte, error)) (Material, bool, error) {
	if m, ok := mergeMaterial(base, left, right); ok {
		return m, true, nil
	}
	mode := base.Metadata.Mode
	if mode == Opaque || mode != left.Metadata.Mode || mode != right.Metadata.Mode || load == nil {
		return Material{}, false, nil
	}
	materials := []Material{base.Material, left.Material, right.Material}
	for _, m := range materials {
		if m.Identity().Size > MaxMergeBytes {
			return Material{}, false, nil
		}
	}
	var parts [3][]byte
	for i, m := range materials {
		if m.Inline != nil {
			parts[i] = *m.Inline
			continue
		}
		data, err := load(m.Blob)
		if err != nil {
			return Material{}, false, err
		}
		id := m.Identity()
		if uint64(len(data)) != id.Size || sha512.Sum384(data) != id.Digest {
			return Material{}, false, ErrInvalid
		}
		parts[i] = data
	}
	merged, ok := MergeBytes(mode, parts[0], parts[1], parts[2])
	return Material{Inline: &merged}, ok, nil
}
