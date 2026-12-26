package nexttrust

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/binary"
	"io"
	"maps"
	"math"
	"slices"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/internal/nextcandidate"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
	"github.com/enbu-net/enbu/pkg/secretmem"
	"github.com/enbu-net/enbu/pkg/signing"
)

// CandidateStreamedMemberCreate is a local candidate-only opaque,
// nonempty Blob creation input. The exact declared length and EOF are
// checked by the existing streamed primitive. No byte-buffer input.
type CandidateStreamedMemberCreate struct {
	Metadata nextwire.Metadata
	Size     uint64
	Reader   io.Reader
}

// CandidatePreparedStreamedCreates contains only exact signed/encrypted
// prefix and structural descriptor evidence. It is deliberately not a
// buffered publication plan or receipt. The caller owns ciphertext-only
// staging; later availability must be independently checked again.
type CandidatePreparedStreamedCreates struct {
	root            *candidateStreamedCommitDescriptorRoot
	record, changes []byte
	versions        []nextwire.VersionID
}

func (p *CandidatePreparedStreamedCreates) Records() ([]byte, []byte, error) {
	if p == nil || p.root == nil {
		return nil, nil, artifact.ErrInvalid
	}
	return bytes.Clone(p.record), bytes.Clone(p.changes), nil
}
func (p *CandidatePreparedStreamedCreates) Versions() ([]nextwire.VersionID, error) {
	if p == nil || p.root == nil {
		return nil, artifact.ErrInvalid
	}
	return slices.Clone(p.versions), nil
}
func (p *CandidatePreparedStreamedCreates) Manifest() (CandidateOCIRootBinding, []byte, error) {
	if p == nil || p.root == nil || p.root.encoding == nil {
		return CandidateOCIRootBinding{}, nil, artifact.ErrInvalid
	}
	return p.root.encoding.binding, bytes.Clone(p.root.encoding.wire), nil
}

// PrepareCandidateScaleMemberStreamedCreates reopens actual known
// current accepted role and selected replay before ciphertext staging.
// Only own recipient signer is used, once, after physical reservation.
// Actual new signed Changes and all materials are independently checked.
// Existing buffered path, outbox, pins, default routes and remote
// provider are untouched; no real-user data should enter this fixture.
func PrepareCandidateScaleMemberStreamedCreates(ctx context.Context, source *CandidateDeltaFixtureReader, in *CandidateScaleMemberWriterInput, creates []CandidateStreamedMemberCreate, spool candidateMaterialSpool, signer signing.Signer, b CandidateCreationBudget, oci CandidateOCIBudget) (*CandidatePreparedStreamedCreates, error) {
	if source == nil || signer == nil || spool == nil {
		return nil, artifact.ErrInvalid
	}
	if err := in.checkPosition(); err != nil {
		return nil, err
	}
	if len(in.Edits) != 0 {
		return nil, artifact.ErrInvalid
	}
	if err := candidateStreamedCreateInput(in.Selected, creates, b); err != nil {
		return nil, err
	}
	w := in.Witness
	if err := candidateValidatePublicOwnerRoutes(source, w.owners, w.verified, nil); err != nil {
		return nil, err
	}
	return secretmem.Run(func() (*CandidatePreparedStreamedCreates, error) {
		reader, err := source.candidateSeriesOperation(maps.Clone(w.verified))
		if err != nil {
			return nil, err
		}
		scope, err := candidateOpenScaleMemberScope(ctx, reader, in, b.Fixture)
		if err != nil {
			return nil, err
		}
		defer scope.close()
		role := scope.roles[scope.trust.device]
		if role == nil || !slices.Contains(role.person.Rights, nextwire.WriteRight) || !signer.Public().Equal(role.card.Key) {
			return nil, artifact.ErrAuthority
		}
		current, err := candidateOpenMemberWriterReplay(ctx, reader, scope, &w.snapshot, in.Selected, b.Fixture)
		if err != nil {
			return nil, err
		}
		defer current.close()
		if len(creates) > current.core.remainingVersions {
			return nil, nextwire.ErrPayloadBudget
		}
		return candidateAuthorStreamedCreates(ctx, reader, scope, current, role.card, creates, spool, signer, b, oci)
	})
}
func candidateStreamedCreateInput(selected []CandidateFixtureLocator, creates []CandidateStreamedMemberCreate, b CandidateCreationBudget) error {
	if len(creates) == 0 || len(creates) > b.Fixture.Replay.MaxVersions || len(creates) > b.Fixture.Payload.MaxItems || len(creates) > b.Fixture.Material.MaxRequests || len(creates) > b.MaxChunks || b.MaxChunks > 4096 || len(selected) >= b.Fixture.Replay.MaxCommits || len(selected) > 4096 {
		return nextwire.ErrPayloadBudget
	}
	if err := candidateMemberSelectedRoots(selected); err != nil {
		return err
	}
	for i := range creates {
		c := &creates[i]
		if c.Reader == nil || c.Metadata.Merge != nextwire.MergeOpaque || c.Metadata.Tags == nil || c.Metadata.Annotations == nil {
			return artifact.ErrInvalid
		}
		if len(c.Metadata.Tags) > b.Fixture.Payload.MaxItems || len(c.Metadata.Annotations) > b.Fixture.Payload.MaxItems {
			return nextwire.ErrPayloadBudget
		}
		chunks, err := candidateStreamChunkCount(c.Size, b)
		if err != nil {
			return err
		}
		if c.Size > math.MaxInt || chunks <= 0 || b.MaxPlanBytes <= 0 || c.Size > uint64(b.MaxPlanBytes) {
			return nextwire.ErrPayloadBudget
		}
		b.MaxPlanBytes -= int(c.Size)
		b.MaxMaterialBytes -= int(c.Size)
		b.Fixture.Material.MaxFetchedBytes -= c.Size
		b.MaxChunks -= chunks
		b.Fixture.Material.MaxChunks -= uint64(chunks)
		b.Fixture.Material.MaxRequests--
	}
	return nil
}

type candidateStreamedCreateStage struct {
	edits    []nextwire.Edit
	observed []candidateStreamMaterialReadback
}

func (s *candidateStreamedCreateStage) close() { candidateClearMemberEdits(s.edits) }

func candidateStageStreamedCreates(ctx context.Context, scope *candidateAuthenticatedScope, current *candidateMemberWriterReplay, creates []CandidateStreamedMemberCreate, spool candidateMaterialSpool, b CandidateCreationBudget) (*candidateStreamedCreateStage, error) {
	stage := &candidateStreamedCreateStage{edits: make([]nextwire.Edit, 0, len(creates)), observed: make([]candidateStreamMaterialReadback, 0, len(creates))}
	keep := false
	defer func() {
		if !keep {
			stage.close()
		}
	}()
	ids := make(map[nextwire.ArtifactID]bool, len(current.core.live)+len(creates))
	for _, live := range current.core.live {
		ids[live.Version.Artifact] = true
	}
	a := scope.trust.anchor
	for i := range creates {
		c := &creates[i]
		creation := &nextwire.Creation{Anchor: a.ref}
		if _, err := rand.Read(creation.Nonce[:]); err != nil {
			return nil, err
		}
		id := nextwire.CreatedArtifactID(*creation)
		if ids[id] {
			return nil, artifact.ErrInvalid
		}
		ids[id] = true
		blob, err := candidateAuthorStreamedMaterial(ctx, a.body.Workspace, a.body.Scope, c.Reader, c.Size, spool, b)
		if err != nil {
			return nil, err
		}
		stage.edits = append(stage.edits, nextwire.Edit{Artifact: id, Create: creation, Observed: []nextwire.VersionID{}, Value: &nextwire.ArtifactValue{Metadata: c.Metadata, Material: nextwire.ArtifactMaterial{Blob: blob}}})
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

func candidateAuthorStreamedCreates(ctx context.Context, reader candidateObjectReader, scope *candidateAuthenticatedScope, current *candidateMemberWriterReplay, card *nextwire.DeviceCard, creates []CandidateStreamedMemberCreate, spool candidateMaterialSpool, signer signing.Signer, b CandidateCreationBudget, oci CandidateOCIBudget) (*CandidatePreparedStreamedCreates, error) {
	stage, err := candidateStageStreamedCreates(ctx, scope, current, creates, spool, b)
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
	root, err := candidateDescribeObservedStreamedCommitRoots(ref, record, changes, stage.observed, b, oci)
	if err != nil {
		return nil, err
	}
	p := &CandidatePreparedStreamedCreates{root: root, record: record, changes: changes, versions: make([]nextwire.VersionID, len(stage.edits))}
	for i, e := range stage.edits {
		p.versions[i] = nextwire.VersionID{Commit: ref.Statement, Artifact: e.Artifact}
	}
	if err = candidateCheckPreparedStreamedCreates(ctx, reader, scope, current, stage, p, spool, b, oci); err != nil {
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
