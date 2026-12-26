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
type candidateStreamedCreatePrefixReader struct {
	base candidateObjectReader
	p    *CandidatePreparedStreamedCreates
}

func (r *candidateStreamedCreatePrefixReader) Get(ctx context.Context, loc *CandidateFixtureLocator, id nextwire.ObjectID, maxBytes int) ([]byte, error) {
	if loc == nil {
		return nil, artifact.ErrInvalid
	}
	if *loc != r.p.root.locator {
		return r.base.Get(ctx, loc, id, maxBytes)
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	for i, raw := range [][]byte{r.p.record, r.p.changes} {
		d := r.p.root.inventory[i]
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
func candidateCheckPreparedStreamedCreates(ctx context.Context, reader candidateObjectReader, scope *candidateAuthenticatedScope, current *candidateMemberWriterReplay, stage *candidateStreamedCreateStage, p *CandidatePreparedStreamedCreates, spool candidateMaterialSpool, b CandidateCreationBudget, oci CandidateOCIBudget) error {
	r := &candidateStreamedCreatePrefixReader{base: reader, p: p}
	fresh, err := candidateCommit(ctx, r, scope, &p.root.locator, b.Fixture)
	if err != nil {
		return err
	}
	rec := &fresh.record
	defer candidateClearMemberEdits(rec.changes.Edits)
	if !rec.valid() || rec.ref != p.root.locator.Owner || rec.author != scope.trust.device || len(rec.changes.Edits) != len(stage.edits) || len(rec.changes.Edits) != len(p.versions) {
		return ErrReference
	}
	blobs, err := candidateVerifyStreamedCreateEdits(scope, stage, p, rec)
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
	observed, err := candidateObserveStreamedMaterials(ctx, a.body.Workspace, a.body.Scope, spool, blobs, b)
	if err != nil {
		return err
	}
	root, err := candidateDescribeObservedStreamedCommitRoots(rec.ref, p.record, p.changes, observed, b, oci)
	if err != nil {
		return err
	}
	if root.matches(&p.root.encoding.binding, &p.root.encoding.manifest) != nil || !bytes.Equal(root.encoding.wire, p.root.encoding.wire) {
		return ErrReference
	}
	return ctx.Err()
}

func candidateVerifyStreamedCreateEdits(scope *candidateAuthenticatedScope, stage *candidateStreamedCreateStage, p *CandidatePreparedStreamedCreates, rec *replayRecord) ([]*nextwire.BlobMaterial, error) {
	if rec.changes.Origin != nil {
		return nil, ErrReference
	}
	blobs := make([]*nextwire.BlobMaterial, 0, len(rec.changes.Edits))
	for i := range rec.changes.Edits {
		e, want := &rec.changes.Edits[i], &stage.edits[i]
		if e.Create == nil || *e.Create != *want.Create || e.Create.Anchor != scope.trust.anchor.ref || e.Base != nil || len(e.Observed) != 0 || e.Artifact != want.Artifact || p.versions[i] != (nextwire.VersionID{Commit: rec.ref.Statement, Artifact: e.Artifact}) || !candidateExactStreamedValue(e.Value, want.Value) {
			return nil, ErrReference
		}
		blobs = append(blobs, e.Value.Material.Blob)
	}
	return blobs, nil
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
