package nexttrust

import (
	"crypto/subtle"
	"slices"

	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
)

// Derive replay/base shape from the actual independently authenticated
// decrypted signed edits, never from caller-supplied metadata or keys.
func candidateReopenedEditShapes(scope *candidateAuthenticatedScope, current *candidateMemberWriterReplay, rec *replayRecord, versions []nextwire.VersionID) ([]CandidateMemberEdit, []*nextwire.BlobMaterial, error) {
	shapes := make([]CandidateMemberEdit, 0, len(rec.changes.Edits))
	blobs := make([]*nextwire.BlobMaterial, 0, len(rec.changes.Edits))
	seen := make(map[nextwire.ArtifactID]bool, len(rec.changes.Edits))
	for i := range rec.changes.Edits {
		e := &rec.changes.Edits[i]
		if e.Base != nil || versions[i] != (nextwire.VersionID{Commit: rec.ref.Statement, Artifact: e.Artifact}) {
			return nil, nil, ErrReference
		}
		shape, err := candidateReopenedEditShape(scope, e, seen)
		if err != nil {
			return nil, nil, err
		}
		if shape.Kind == CandidateMemberReplace {
			base, err := candidateMemberSingleBase(current.core, &shape)
			if err != nil {
				return nil, nil, err
			}
			if prior := base.Value.Material.Blob; prior != nil && subtle.ConstantTimeCompare(prior.DEK, e.Value.Material.Blob.DEK) == 1 {
				return nil, nil, ErrReference
			}
		}
		shapes = append(shapes, shape)
		if e.Value != nil {
			blobs = append(blobs, e.Value.Material.Blob)
		}
	}
	return shapes, blobs, nil
}
func candidateReopenedEditShape(scope *candidateAuthenticatedScope, e *nextwire.Edit, seen map[nextwire.ArtifactID]bool) (CandidateMemberEdit, error) {
	if e.Value != nil && (e.Value.Metadata.Merge != nextwire.MergeOpaque || e.Value.Material.Blob == nil || e.Value.Material.Inline != nil) {
		return CandidateMemberEdit{}, ErrHandoverUnsupported
	}
	kind := CandidateMemberReplace
	id := e.Artifact
	if e.Create != nil {
		if e.Create.Anchor != scope.trust.anchor.ref || nextwire.CreatedArtifactID(*e.Create) != e.Artifact {
			return CandidateMemberEdit{}, ErrReference
		}
		kind = CandidateMemberCreate
		id = nextwire.ArtifactID{}
	} else if e.Value == nil {
		kind = CandidateMemberDelete
	}
	if err := candidateMemberEditFields(kind, id, e.Observed, e.Value != nil, seen); err != nil {
		return CandidateMemberEdit{}, err
	}
	return CandidateMemberEdit{Kind: kind, Artifact: id, Observed: slices.Clone(e.Observed)}, nil
}
