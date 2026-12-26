package nexttrust

import (
	"bytes"
	"context"
	"crypto/sha256"
	"maps"
	"slices"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
	"github.com/enbu-net/enbu/pkg/secretmem"
)

// CandidateStreamedStagedInput is supplied expected immutable data, not
// a trusted local intent or prior authorization. The prefix and physical
// manifest must be independently reconstructed from actual signed content
// and fresh material readback within an accepted member context.
type CandidateStreamedStagedInput struct {
	Binding                   CandidateOCIRootBinding
	Record, Changes, Manifest []byte
	Versions                  []nextwire.VersionID
}

// CandidateReopenedStreamedEdits is distinct from newly authored
// preparation. It proves this exact observation only, never that the
// supplied staged input is the caller's original intent or newest state.
type CandidateReopenedStreamedEdits struct {
	checked *CandidatePreparedStreamedEdits
}

func (p *CandidateReopenedStreamedEdits) Versions() ([]nextwire.VersionID, error) {
	if p == nil {
		return nil, artifact.ErrInvalid
	}
	return p.checked.Versions()
}
func (p *CandidateReopenedStreamedEdits) Manifest() (CandidateOCIRootBinding, []byte, error) {
	if p == nil {
		return CandidateOCIRootBinding{}, nil, artifact.ErrInvalid
	}
	return p.checked.Manifest()
}
func (p *CandidateReopenedStreamedEdits) Records() ([]byte, []byte, error) {
	if p == nil {
		return nil, nil, artifact.ErrInvalid
	}
	return p.checked.Records()
}

// ReopenCandidateScaleMemberStreamedEdits is signerless and has only
// a read-capable staged source. Exact known accepted role, selected
// replay, signed Changes/old base/new material and physical manifest are
// verified again. No persistence, remote publication or local intent trust.
func ReopenCandidateScaleMemberStreamedEdits(ctx context.Context, source *CandidateDeltaFixtureReader, in *CandidateScaleMemberWriterInput, staged *CandidateStreamedStagedInput, spool candidateMaterialReadSpool, b CandidateCreationBudget, oci CandidateOCIBudget) (*CandidateReopenedStreamedEdits, error) {
	if source == nil || spool == nil || staged == nil {
		return nil, artifact.ErrInvalid
	}
	if err := in.checkPosition(); err != nil {
		return nil, err
	}
	if len(in.Edits) != 0 {
		return nil, artifact.ErrInvalid
	}
	if b.MaxMaterialBytes < 0 || b.MaxChunks < 0 || b.MaxChunks > 4096 || b.MaxPlanBytes <= 0 || len(in.Selected) >= b.Fixture.Replay.MaxCommits || len(in.Selected) > 4096 {
		return nil, nextwire.ErrPayloadBudget
	}
	if err := candidateMemberSelectedRoots(in.Selected); err != nil {
		return nil, err
	}
	detached, err := candidateCheckedStagedPrefix(staged, &in.Expected, b, oci)
	if err != nil {
		return nil, err
	}
	w := in.Witness
	if err = candidateValidatePublicOwnerRoutes(source, w.owners, w.verified, nil); err != nil {
		return nil, err
	}
	return secretmem.Run(func() (*CandidateReopenedStreamedEdits, error) {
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
		if role == nil || !slices.Contains(role.person.Rights, nextwire.WriteRight) {
			return nil, artifact.ErrAuthority
		}
		current, err := candidateOpenMemberWriterReplay(ctx, reader, scope, &w.snapshot, in.Selected, b.Fixture)
		if err != nil {
			return nil, err
		}
		defer current.close()
		return candidateReopenStreamedEdits(ctx, reader, scope, current, detached, spool, b, oci)
	})
}

type candidateStagedPrefix struct {
	input                 CandidateStreamedStagedInput
	prefix                []candidateFixtureDescriptor
	expectedVersionDigest *candidateStreamedVersionDigest
}

func candidateCheckedStagedPrefix(in *CandidateStreamedStagedInput, position *CandidatePinValue, b CandidateCreationBudget, oci CandidateOCIBudget) (*candidateStagedPrefix, error) {
	if len(in.Versions) == 0 || len(in.Versions) > b.Fixture.Replay.MaxVersions || len(in.Versions) > b.Fixture.Payload.MaxItems || len(in.Versions) > 4096 {
		return nil, nextwire.ErrPayloadBudget
	}
	return candidateCheckedStagedPrefixCore(in, position, b, oci)
}
func candidateCheckedStagedPrefixCore(in *CandidateStreamedStagedInput, position *CandidatePinValue, b CandidateCreationBudget, oci CandidateOCIBudget) (*candidateStagedPrefix, error) {
	if len(in.Record) == 0 || len(in.Record) > b.Fixture.MaxRecordBytes || len(in.Changes) == 0 || len(in.Changes) > b.Fixture.MaxPackBytes || len(in.Manifest) == 0 || len(in.Manifest) > oci.MaxManifestBytes || oci.MaxManifestBytes <= 0 || oci.MaxManifestBytes > 64<<20 {
		return nil, nextwire.ErrPayloadBudget
	}

	loc := &in.Binding.Locator
	if !candidateScaleReceiptLocator(loc, loc.Owner, CandidateFixtureCommitRoot) || in.Binding.Manifest != CandidateOCIManifestID(sha256.Sum256(in.Manifest)) {
		return nil, ErrReference
	}
	prefix, err := candidateStreamedCommitPrefix(loc.Owner, in.Record, in.Changes, position.Workspace, position.Scope, b)
	if err != nil {
		return nil, err
	}
	desc, err := candidateDecodeOCIManifest(in.Manifest, loc, oci)
	if err != nil {
		return nil, err
	}
	if len(desc) > b.MaxChunks+2 {
		return nil, nextwire.ErrPayloadBudget
	}
	for _, d := range prefix {
		layer, ok := desc[d.Object]
		if !ok || layer.Size <= 0 || uint64(layer.Size) != d.Bytes {
			return nil, ErrReference
		}
	}
	out := *in
	out.Record = bytes.Clone(in.Record)
	out.Changes = bytes.Clone(in.Changes)
	out.Manifest = bytes.Clone(in.Manifest)
	out.Versions = slices.Clone(in.Versions)
	return &candidateStagedPrefix{input: out, prefix: prefix}, nil
}

func candidateReopenStreamedEdits(ctx context.Context, reader candidateObjectReader, scope *candidateAuthenticatedScope, current *candidateMemberWriterReplay, detached *candidateStagedPrefix, spool candidateMaterialReadSpool, b CandidateCreationBudget, oci CandidateOCIBudget) (*CandidateReopenedStreamedEdits, error) {
	in := &detached.input
	r := &candidateStreamedPrefixReader{base: reader, loc: in.Binding.Locator, prefix: detached.prefix, record: in.Record, changes: in.Changes}
	fresh, err := candidateCommit(ctx, r, scope, &in.Binding.Locator, b.Fixture)
	if err != nil {
		return nil, err
	}
	rec := &fresh.record
	defer candidateClearMemberEdits(rec.changes.Edits)
	if !rec.valid() || rec.author != scope.trust.device || rec.ref != in.Binding.Locator.Owner || rec.changes.Origin != nil {
		return nil, ErrReference
	}
	versions, err := candidateReopenedVersions(rec, detached, b)
	if err != nil {
		return nil, err
	}
	shapes, blobs, err := candidateReopenedEditShapes(scope, current, rec, versions)
	if err != nil {
		return nil, err
	}
	if err = candidateMemberWriterReplayAllowance(current.core, shapes); err != nil {
		return nil, err
	}
	remaining, err := candidateStreamedAfterBaseBudget(ctx, reader, scope, current, shapes, b)
	if err != nil {
		return nil, err
	}
	records := slices.Concat(current.records, []*replayRecord{rec})
	replay, err := replayEpochCore(scope.trust.anchor, current.snapshot.candidates, records, b.Fixture.Replay)
	if err != nil {
		return nil, err
	}
	if len(replay.applied) != len(records) {
		return nil, ErrCandidateCoverageMismatch
	}
	a := scope.trust.anchor
	var observed []candidateStreamMaterialReadback
	if len(blobs) > 0 {
		observed, err = candidateObserveStreamedMaterials(ctx, a.body.Workspace, a.body.Scope, spool, blobs, remaining)
		if err != nil {
			return nil, err
		}
	}
	root, err := candidateDescribePreparedStreamedRoot(scope, rec.ref, in.Record, in.Changes, observed, remaining, oci)
	if err != nil {
		return nil, err
	}
	if root.encoding.binding != in.Binding || !bytes.Equal(root.encoding.wire, in.Manifest) {
		return nil, ErrReference
	}
	if err = ctx.Err(); err != nil {
		return nil, err
	}
	return &CandidateReopenedStreamedEdits{checked: &CandidatePreparedStreamedEdits{root: root, record: in.Record, changes: in.Changes, versions: versions}}, nil
}

// Signed local intent recovery has no clear version IDs in its input.
// Only after authenticated Changes derive ordered IDs and compare the
// independently signed local digest; plain observation compares list.
func candidateReopenedVersions(rec *replayRecord, stage *candidateStagedPrefix, b CandidateCreationBudget) ([]nextwire.VersionID, error) {
	n := len(rec.changes.Edits)
	if n == 0 || n > 4096 || n > b.Fixture.Replay.MaxVersions || n > b.Fixture.Payload.MaxItems {
		return nil, nextwire.ErrPayloadBudget
	}
	versions := make([]nextwire.VersionID, n)
	for i, e := range rec.changes.Edits {
		versions[i] = nextwire.VersionID{Commit: rec.ref.Statement, Artifact: e.Artifact}
	}
	if stage.expectedVersionDigest != nil {
		got, err := candidateStreamedVersionsDigest(versions)
		if err != nil {
			return nil, err
		}
		if got != *stage.expectedVersionDigest {
			return nil, ErrReference
		}
	} else if !slices.Equal(versions, stage.input.Versions) {
		return nil, ErrReference
	}
	return versions, nil
}
