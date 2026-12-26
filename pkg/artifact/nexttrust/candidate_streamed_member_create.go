package nexttrust

import (
	"bytes"
	"context"
	"io"
	"maps"
	"math"
	"slices"

	"github.com/enbu-net/enbu/pkg/artifact"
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

// CandidatePreparedStreamedEdits contains only exact signed/encrypted
// prefix and structural descriptor evidence. It is deliberately not a
// buffered publication plan or receipt. The caller owns ciphertext-only
// staging; later availability must be independently checked again.
type CandidatePreparedStreamedEdits struct {
	root            *candidateStreamedCommitDescriptorRoot
	record, changes []byte
	versions        []nextwire.VersionID
	original        *candidateStreamedIntentContext
}

func (p *CandidatePreparedStreamedEdits) Records() ([]byte, []byte, error) {
	if p == nil || p.root == nil {
		return nil, nil, artifact.ErrInvalid
	}
	return bytes.Clone(p.record), bytes.Clone(p.changes), nil
}
func (p *CandidatePreparedStreamedEdits) Versions() ([]nextwire.VersionID, error) {
	if p == nil || p.root == nil {
		return nil, artifact.ErrInvalid
	}
	return slices.Clone(p.versions), nil
}
func (p *CandidatePreparedStreamedEdits) Manifest() (CandidateOCIRootBinding, []byte, error) {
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
func PrepareCandidateScaleMemberStreamedCreates(ctx context.Context, source *CandidateDeltaFixtureReader, in *CandidateScaleMemberWriterInput, creates []CandidateStreamedMemberCreate, spool candidateMaterialSpool, signer signing.Signer, b CandidateCreationBudget, oci CandidateOCIBudget) (*CandidatePreparedStreamedEdits, error) {
	if len(creates) > 4096 {
		return nil, nextwire.ErrPayloadBudget
	}
	edits := make([]CandidateStreamedMemberEdit, len(creates))
	for i := range creates {
		edits[i] = CandidateStreamedMemberEdit{Kind: CandidateMemberCreate, Value: &creates[i]}
	}
	return PrepareCandidateScaleMemberStreamedEdits(ctx, source, in, edits, spool, signer, b, oci)
}

// CandidateStreamedMemberEdit carries only actual new streamed values
// or an explicit delete. Replace/delete require one exact observed base.
type CandidateStreamedMemberEdit struct {
	Kind     CandidateMemberEditKind
	Artifact nextwire.ArtifactID
	Observed []nextwire.VersionID
	Value    *CandidateStreamedMemberCreate
}

func PrepareCandidateScaleMemberStreamedEdits(ctx context.Context, source *CandidateDeltaFixtureReader, in *CandidateScaleMemberWriterInput, edits []CandidateStreamedMemberEdit, spool candidateMaterialSpool, signer signing.Signer, b CandidateCreationBudget, oci CandidateOCIBudget) (*CandidatePreparedStreamedEdits, error) {
	if source == nil || signer == nil || spool == nil {
		return nil, artifact.ErrInvalid
	}
	if err := in.checkPosition(); err != nil {
		return nil, err
	}
	if len(in.Edits) != 0 {
		return nil, artifact.ErrInvalid
	}
	bound := *in
	bound.Selected = slices.Clone(in.Selected)
	in = &bound
	shapes, err := candidateStreamedEditInput(in.Selected, edits, b)
	if err != nil {
		return nil, err
	}
	original, err := candidateNewStreamedIntentContext(in)
	if err != nil {
		return nil, err
	}
	w := in.Witness
	if err = candidateValidatePublicOwnerRoutes(source, w.owners, w.verified, nil); err != nil {
		return nil, err
	}
	return secretmem.Run(func() (*CandidatePreparedStreamedEdits, error) {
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
		if err = candidateMemberWriterReplayAllowance(current.core, shapes); err != nil {
			return nil, err
		}
		remaining, err := candidateStreamedAfterBaseBudget(ctx, reader, scope, current, shapes, b)
		if err != nil {
			return nil, err
		}
		if err = candidateStreamedNewValueBudgets(edits, remaining); err != nil {
			return nil, err
		}
		p, err := candidateAuthorStreamedEdits(ctx, reader, scope, current, role.card, edits, shapes, spool, signer, b, remaining, oci)
		if err != nil {
			return nil, err
		}
		p.original = original
		return p, nil
	})
}

// Projection contains only replay/base fields. It is not a buffered
// material input and is never used for buffered authoring/shape checks.
func candidateStreamedEditInput(selected []CandidateFixtureLocator, edits []CandidateStreamedMemberEdit, b CandidateCreationBudget) ([]CandidateMemberEdit, error) {
	if len(edits) == 0 || len(edits) > b.Fixture.Replay.MaxVersions || len(edits) > b.Fixture.Payload.MaxItems || len(edits) > 4096 || b.MaxMaterialBytes < 0 || b.MaxChunks < 0 || b.MaxChunks > 4096 || b.MaxPlanBytes <= 0 || len(selected) >= b.Fixture.Replay.MaxCommits || len(selected) > 4096 {
		return nil, nextwire.ErrPayloadBudget
	}
	if err := candidateMemberSelectedRoots(selected); err != nil {
		return nil, err
	}
	seen := make(map[nextwire.ArtifactID]bool, len(edits))
	shapes := make([]CandidateMemberEdit, len(edits))
	for i := range edits {
		e := &edits[i]
		if err := candidateMemberEditFields(e.Kind, e.Artifact, e.Observed, e.Value != nil, seen); err != nil {
			return nil, err
		}
		shapes[i] = CandidateMemberEdit{Kind: e.Kind, Artifact: e.Artifact, Observed: slices.Clone(e.Observed)}
	}
	if err := candidateStreamedNewValueBudgets(edits, b); err != nil {
		return nil, err
	}
	return shapes, nil
}
func candidateStreamedNewValueBudgets(edits []CandidateStreamedMemberEdit, b CandidateCreationBudget) error {
	for i := range edits {
		c := edits[i].Value
		if c == nil {
			continue
		}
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
func candidateStreamedAfterBaseBudget(ctx context.Context, reader candidateObjectReader, scope *candidateAuthenticatedScope, current *candidateMemberWriterReplay, shapes []CandidateMemberEdit, b CandidateCreationBudget) (CandidateCreationBudget, error) {
	material := &candidateMaterialContext{reader: reader, budget: b.Fixture.Material}
	if err := candidateCheckMemberWriterBasesWithContext(ctx, scope, current, shapes, material); err != nil {
		return CandidateCreationBudget{}, err
	}
	// The existing base verifier charges requests and fetched Blob
	// positions/plaintext; inline values retain existing zero-fetch cost.
	b.Fixture.Material = material.budget
	return b, nil
}
