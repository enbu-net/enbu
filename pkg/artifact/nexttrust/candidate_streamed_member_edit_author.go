package nexttrust

import (
	"context"
	"crypto/rand"
	"encoding/binary"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/internal/nextcandidate"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
	"github.com/enbu-net/enbu/pkg/signing"
)

type candidateStreamedEditStage struct {
	edits    []nextwire.Edit
	observed []candidateStreamMaterialReadback
}

func (s *candidateStreamedEditStage) close() { candidateClearMemberEdits(s.edits) }

func candidateStageStreamedEdits(ctx context.Context, scope *candidateAuthenticatedScope, current *candidateMemberWriterReplay, requested []CandidateStreamedMemberEdit, spool candidateMaterialSpool, b CandidateCreationBudget) (*candidateStreamedEditStage, error) {
	stage := &candidateStreamedEditStage{edits: make([]nextwire.Edit, 0, len(requested)), observed: make([]candidateStreamMaterialReadback, 0, len(requested))}
	keep := false
	defer func() {
		if !keep {
			stage.close()
		}
	}()
	ids := make(map[nextwire.ArtifactID]bool, len(current.core.live)+len(requested))
	for _, live := range current.core.live {
		ids[live.Version.Artifact] = true
	}
	a := scope.trust.anchor
	for i := range requested {
		req := &requested[i]
		edit := nextwire.Edit{Artifact: req.Artifact, Observed: append([]nextwire.VersionID{}, req.Observed...)}
		if req.Kind == CandidateMemberCreate {
			creation := &nextwire.Creation{Anchor: a.ref}
			if _, err := rand.Read(creation.Nonce[:]); err != nil {
				return nil, err
			}
			edit.Artifact = nextwire.CreatedArtifactID(*creation)
			if ids[edit.Artifact] {
				return nil, artifact.ErrInvalid
			}
			ids[edit.Artifact] = true
			edit.Create = creation
		}
		if req.Value == nil {
			stage.edits = append(stage.edits, edit)
			continue
		}
		c := req.Value
		blob, err := candidateAuthorStreamedMaterial(ctx, a.body.Workspace, a.body.Scope, c.Reader, c.Size, spool, b)
		if err != nil {
			return nil, err
		}
		edit.Value = &nextwire.ArtifactValue{Metadata: c.Metadata, Material: nextwire.ArtifactMaterial{Blob: blob}}
		stage.edits = append(stage.edits, edit)

		observed, err := observeCandidateStreamMaterialDescriptors(ctx, a.body.Workspace, a.body.Scope, spool, blob, b)
		if err != nil {
			return nil, err
		}
		if err = candidateConsumeStreamObservation(&b, &observed); err != nil {
			return nil, err
		}
		stage.observed = append(stage.observed, observed)
	}
	keep = true
	return stage, nil
}

func candidateAuthorStreamedEdits(ctx context.Context, reader candidateObjectReader, scope *candidateAuthenticatedScope, current *candidateMemberWriterReplay, card *nextwire.DeviceCard, requested []CandidateStreamedMemberEdit, shapes []CandidateMemberEdit, spool candidateMaterialSpool, signer signing.Signer, original, b CandidateCreationBudget, oci CandidateOCIBudget) (*CandidatePreparedStreamedEdits, error) {
	stage, err := candidateStageStreamedEdits(ctx, scope, current, requested, spool, b)
	if err != nil {
		return nil, err
	}
	defer stage.close()
	a := scope.trust.anchor
	plain, err := nextwire.EncodeChangesPayload(&nextwire.ChangesPayload{ObservedAnchor: a.ref, Edits: stage.edits}, b.Fixture.Payload)
	if err != nil {
		return nil, err
	}
	defer clear(plain)
	changes, changesID, err := nextcandidate.SealPack(a.body.Workspace, a.body.Scope, nextwire.Changes, scope.key, plain, b.Fixture.Payload.MaxBytes, b.Fixture.MaxPackBytes)
	if err != nil {
		return nil, err
	}
	body, statement, err := nextwire.EncodeCommitBody(a.body.Workspace, a.body.Scope, a.ref, scope.trust.device, changesID, b.Fixture.MaxRecordBytes)
	if err != nil {
		return nil, err
	}
	if err = candidateReserveStreamedCreateRoot(statement, changesID, len(changes), stage.observed, b, oci); err != nil {
		return nil, err
	}
	if err = ctx.Err(); err != nil {
		return nil, err
	}
	sig, err := nextwire.SignStatement(nextwire.CommitStatement, body, card, signer, b.Fixture.MaxRecordBytes)
	if err != nil {
		return nil, err
	}
	record, ref, err := nextwire.EncodeCommitEnvelope(body, sig, b.Fixture.MaxRecordBytes)
	if err != nil {
		return nil, err
	}
	root, err := candidateDescribePreparedStreamedRoot(scope, ref, record, changes, stage.observed, b, oci)
	if err != nil {
		return nil, err
	}
	p := &CandidatePreparedStreamedEdits{root: root, record: record, changes: changes, versions: make([]nextwire.VersionID, len(stage.edits))}
	for i, e := range stage.edits {
		p.versions[i] = nextwire.VersionID{Commit: ref.Statement, Artifact: e.Artifact}
	}
	if err = candidateCheckPreparedStreamedEdits(ctx, reader, scope, current, stage, p, shapes, spool, original, oci); err != nil {
		return nil, err
	}
	return p, nil
}

// Budget-only reservation, never an accepted record or root. Digest
// hex lengths and CBOR fixed-width IDs are invariant, and maximum record
// size bounds actual size encoding. A unique unused placeholder ObjectID
// models only the unknown signature envelope length before signer use.
func candidateReserveStreamedCreateRoot(statement nextwire.StatementID, changesID nextwire.ObjectID, changesBytes int, observed []candidateStreamMaterialReadback, b CandidateCreationBudget, oci CandidateOCIBudget) error {
	if b.Fixture.MaxRecordBytes <= 0 || changesBytes <= 0 {
		return nextwire.ErrPayloadBudget
	}
	occupied := map[nextwire.ObjectID]bool{changesID: true}
	for _, o := range observed {
		for _, d := range o.ordered {
			occupied[d.Object] = true
		}
	}
	var placeholder nextwire.ObjectID
	for i := uint64(1); i <= uint64(len(occupied))+1; i++ {
		binary.BigEndian.PutUint64(placeholder[:8], i)
		if !occupied[placeholder] {
			break
		}
	}
	if occupied[placeholder] || placeholder == (nextwire.ObjectID{}) {
		return artifact.ErrInvalid
	}
	owner := nextwire.RecordRef{Statement: statement, Object: placeholder}
	prefix := []candidateFixtureDescriptor{{Object: placeholder, Bytes: uint64(b.Fixture.MaxRecordBytes)}, {Object: changesID, Bytes: uint64(changesBytes)}}
	inv, err := candidateStreamedUniqueInventory(prefix, observed, b)
	if err != nil {
		return err
	}
	loc, err := candidateStreamedDescriptorLocator(owner, inv, b.MaxPlanBytes, b.MaxChunks+2, oci)
	if err != nil {
		return err
	}
	layers, err := candidateStreamedOCILayers(inv)
	if err != nil {
		return err
	}
	_, err = candidateEncodeFixtureOCIManifest(&loc, layers, oci)
	return err
}

func candidateDescribePreparedStreamedRoot(scope *candidateAuthenticatedScope, owner nextwire.RecordRef, record, changes []byte, observed []candidateStreamMaterialReadback, b CandidateCreationBudget, oci CandidateOCIBudget) (*candidateStreamedCommitDescriptorRoot, error) {
	if len(observed) > 0 {
		return candidateDescribeObservedStreamedCommitRoots(owner, record, changes, observed, b, oci)
	}
	a := scope.trust.anchor
	prefix, err := candidateStreamedCommitPrefix(owner, record, changes, a.body.Workspace, a.body.Scope, b)
	if err != nil {
		return nil, err
	}
	return candidateBuildStreamedRoot(owner, prefix, b, oci)
}
