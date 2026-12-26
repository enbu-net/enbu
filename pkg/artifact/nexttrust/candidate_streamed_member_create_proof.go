package nexttrust

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"maps"
	"slices"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
)

// A private operation-only reader exposes exactly the new checked root
// prefix. It never substitutes staging for any existing trusted root.
type candidateStreamedPrefixReader struct {
	base            candidateObjectReader
	loc             CandidateFixtureLocator
	prefix          []candidateFixtureDescriptor
	record, changes []byte
}

func (r *candidateStreamedPrefixReader) Get(ctx context.Context, loc *CandidateFixtureLocator, id nextwire.ObjectID, maxBytes int) ([]byte, error) {
	if loc == nil {
		return nil, artifact.ErrInvalid
	}
	if *loc != r.loc {
		return r.base.Get(ctx, loc, id, maxBytes)
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	for i, raw := range [][]byte{r.record, r.changes} {
		d := r.prefix[i]
		if id != d.Object {
			continue
		}
		if len(raw) > maxBytes || maxBytes <= 0 {
			return nil, nextwire.ErrPayloadBudget
		}
		if d.Bytes != uint64(len(raw)) || nextwire.ObjectID(sha256.Sum256(raw)) != id {
			return nil, ErrReference
		}
		return bytes.Clone(raw), nil
	}
	return nil, ErrFixtureObjectMissing
}
func candidateCheckPreparedStreamedEdits(ctx context.Context, reader candidateObjectReader, scope *candidateAuthenticatedScope, current *candidateMemberWriterReplay, stage *candidateStreamedEditStage, p *CandidatePreparedStreamedEdits, shapes []CandidateMemberEdit, spool candidateMaterialReadSpool, b CandidateCreationBudget, oci CandidateOCIBudget) error {
	r := &candidateStreamedPrefixReader{base: reader, loc: p.root.locator, prefix: p.root.inventory[:2], record: p.record, changes: p.changes}
	fresh, err := candidateCommit(ctx, r, scope, &p.root.locator, b.Fixture)
	if err != nil {
		return err
	}
	rec := &fresh.record
	defer candidateClearMemberEdits(rec.changes.Edits)
	if !rec.valid() || rec.ref != p.root.locator.Owner || rec.author != scope.trust.device || len(rec.changes.Edits) != len(stage.edits) || len(rec.changes.Edits) != len(p.versions) {
		return ErrReference
	}
	blobs, err := candidateVerifyStreamedEdits(scope, current, stage, p, rec, shapes)
	if err != nil {
		return err
	}
	// Recheck actual old observed bases independently after signing, and
	// charge the same existing material budget before checking new blobs.
	remaining, err := candidateStreamedAfterBaseBudget(ctx, reader, scope, current, shapes, b)
	if err != nil {
		return err
	}
	records := slices.Concat(current.records, []*replayRecord{rec})
	replay, err := replayEpochCore(scope.trust.anchor, current.snapshot.candidates, records, b.Fixture.Replay)
	if err != nil {
		return err
	}
	if len(replay.applied) != len(records) {
		return ErrCandidateCoverageMismatch
	}
	a := scope.trust.anchor
	var observed []candidateStreamMaterialReadback
	if len(blobs) > 0 {
		observed, err = candidateObserveStreamedMaterials(ctx, a.body.Workspace, a.body.Scope, spool, blobs, remaining)
		if err != nil {
			return err
		}
	}
	root, err := candidateDescribePreparedStreamedRoot(scope, rec.ref, p.record, p.changes, observed, remaining, oci)
	if err != nil {
		return err
	}
	if root.matches(&p.root.encoding.binding, &p.root.encoding.manifest) != nil || !bytes.Equal(root.encoding.wire, p.root.encoding.wire) {
		return ErrReference
	}
	return ctx.Err()
}

func candidateVerifyStreamedEdits(scope *candidateAuthenticatedScope, current *candidateMemberWriterReplay, stage *candidateStreamedEditStage, p *CandidatePreparedStreamedEdits, rec *replayRecord, shapes []CandidateMemberEdit) ([]*nextwire.BlobMaterial, error) {
	if rec.changes.Origin != nil || len(shapes) != len(rec.changes.Edits) {
		return nil, ErrReference
	}
	blobs := make([]*nextwire.BlobMaterial, 0, len(rec.changes.Edits))
	for i := range rec.changes.Edits {
		e, want := &rec.changes.Edits[i], &stage.edits[i]
		if err := candidateExactStreamedEdit(scope, current, e, want, &shapes[i], p.versions[i], rec.ref.Statement); err != nil {
			return nil, err
		}
		if e.Value != nil {
			blobs = append(blobs, e.Value.Material.Blob)
		}
	}
	return blobs, nil
}
func candidateExactStreamedEdit(scope *candidateAuthenticatedScope, current *candidateMemberWriterReplay, e, want *nextwire.Edit, shape *CandidateMemberEdit, version nextwire.VersionID, statement nextwire.StatementID) error {
	if e.Base != nil || !slices.Equal(e.Observed, want.Observed) || e.Artifact != want.Artifact || version != (nextwire.VersionID{Commit: statement, Artifact: e.Artifact}) {
		return ErrReference
	}
	if shape.Kind == CandidateMemberCreate {
		if e.Create == nil || want.Create == nil || *e.Create != *want.Create || e.Create.Anchor != scope.trust.anchor.ref || len(e.Observed) != 0 {
			return ErrReference
		}
	} else if e.Create != nil || want.Create != nil || e.Artifact != shape.Artifact || !slices.Equal(e.Observed, shape.Observed) {
		return ErrReference
	}
	if shape.Kind == CandidateMemberDelete {
		if e.Value != nil || want.Value != nil {
			return ErrReference
		}
		return nil
	}
	if !candidateExactStreamedValue(e.Value, want.Value) {
		return ErrReference
	}
	if shape.Kind == CandidateMemberReplace {
		base, err := candidateMemberSingleBase(current.core, shape)
		if err != nil {
			return err
		}
		if prior := base.Value.Material.Blob; prior != nil && subtle.ConstantTimeCompare(prior.DEK, e.Value.Material.Blob.DEK) == 1 {
			return ErrReference
		}
	}
	return nil
}
func candidateExactStreamedValue(got, want *nextwire.ArtifactValue) bool {
	if got == nil || want == nil || got.Material.Blob == nil || want.Material.Blob == nil || got.Material.Inline != nil || want.Material.Inline != nil {
		return false
	}
	g, w := &got.Metadata, &want.Metadata
	if g.Name != w.Name || g.MediaType != w.MediaType || g.Merge != w.Merge || !slices.Equal(g.Tags, w.Tags) || !maps.Equal(g.Annotations, w.Annotations) {
		return false
	}
	a, b := got.Material.Blob, want.Material.Blob
	return a.Size == b.Size && a.SHA256 == b.SHA256 && slices.Equal(a.Chunks, b.Chunks) && subtle.ConstantTimeCompare(a.DEK, b.DEK) == 1
}
