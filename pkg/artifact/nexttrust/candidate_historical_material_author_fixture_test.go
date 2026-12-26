package nexttrust

import (
	"bytes"
	"context"
	"crypto/rand"
	"slices"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/internal/nextcandidate"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
	"github.com/enbu-net/enbu/pkg/secretmem"
	"github.com/enbu-net/enbu/pkg/signing"
)

type HistoricalMaterialFixtureKindForTest uint8

const (
	HistoricalMaterialGoodForTest HistoricalMaterialFixtureKindForTest = iota
	HistoricalMaterialWrongOrderForTest
	HistoricalMaterialWrongDigestForTest
	HistoricalMaterialWrongSizeForTest
	HistoricalMaterialWrongAEADForTest
)

type HistoricalMaterialFixturePlanForTest struct {
	Kind     HistoricalMaterialFixtureKindForTest
	Bundle   CandidateFixtureBundle
	Locator  CandidateFixtureLocator
	Versions []nextwire.VersionID
}

// PrepareHistoricalMaterialFixturesForTest creates synthetic genuine
// multi-edit direct sources under the verified empty genesis scope,
// before a cut. Variants intentionally have bad material semantics but
// valid signed Commit/Changes and exact physical descriptor bytes. They
// are never applied or imported. This test-only fixture uses existing
// authoring and standard AEAD; no production authoring extension.
func PrepareHistoricalMaterialFixturesForTest(ctx context.Context, source *CandidateDeltaFixtureReader, w *HistoricalControlWitnessForTest, initial *CandidateFixtureInput, current *CandidateScaleAuthorityReceipt, signer signing.Signer, reqs []CandidateCreationInput, b CandidateCreationBudget) ([]HistoricalMaterialFixturePlanForTest, error) {
	if signer == nil || len(reqs) != 2 || reqs[0].Blob || !reqs[1].Blob || len(reqs[1].Data) <= int(nextwire.MaterialChunkBytes) || len(reqs[1].Data) > 2*int(nextwire.MaterialChunkBytes) {
		return nil, artifact.ErrInvalid
	}
	if b.MaxMaterialBytes < 0 || len(reqs[0].Data) > b.MaxMaterialBytes || len(reqs[1].Data) > b.MaxMaterialBytes-len(reqs[0].Data) || b.MaxChunks < 2 || b.MaxChunks > 4096 || b.MaxPlanBytes <= 0 {
		return nil, nextwire.ErrPayloadBudget
	}
	return secretmem.Run(func() ([]HistoricalMaterialFixturePlanForTest, error) {
		audit, err := openHistoricalLateAuditForTest(ctx, source, w, initial, current, b.Fixture)
		if err != nil {
			return nil, err
		}
		if audit.p.value.Sequence != 0 {
			return nil, ErrHandoverUnsupported
		}
		scope, r, anchor, err := audit.scoped(ctx, 0, audit.p.cut.Snapshot)
		if err != nil {
			return nil, err
		}
		defer scope.close()
		role := scope.roles[scope.trust.device]
		if role == nil || !slices.Contains(role.person.Rights, nextwire.WriteRight) || !signer.Public().Equal(role.card.Key) {
			return nil, artifact.ErrAuthority
		}
		snap, err := candidateSnapshot(ctx, r, scope, anchor, &audit.p.cut.Snapshot, b.Fixture)
		if err != nil {
			return nil, err
		}
		if len(snap.candidates) != 0 {
			return nil, ErrHandoverUnsupported
		}
		edits, chunks, err := authorHistoricalFixtureEditsForTest(ctx, anchor, reqs, b)
		if err != nil {
			return nil, err
		}
		defer clearHistoricalFixtureEditsForTest(edits)
		out := make([]HistoricalMaterialFixturePlanForTest, 0, 5)
		for _, kind := range []HistoricalMaterialFixtureKindForTest{HistoricalMaterialGoodForTest, HistoricalMaterialWrongOrderForTest, HistoricalMaterialWrongDigestForTest, HistoricalMaterialWrongSizeForTest, HistoricalMaterialWrongAEADForTest} {
			variant, objects, e := historicalFixtureVariantForTest(edits, chunks, kind, b)
			if e != nil {
				return nil, e
			}
			plan, e := sealHistoricalFixtureEditsForTest(ctx, scope, role.card, signer, variant, objects, kind, b)
			if e != nil {
				return nil, e
			}
			out = append(out, *plan)
		}
		return out, nil
	})
}
func clearHistoricalFixtureEditsForTest(edits []nextwire.Edit) {
	for i := range edits {
		if value := edits[i].Value; value != nil {
			clear(value.Material.Inline)
			if value.Material.Blob != nil {
				clear(value.Material.Blob.DEK)
			}
		}
	}
}
func authorHistoricalFixtureEditsForTest(ctx context.Context, a *AnchorProof, reqs []CandidateCreationInput, b CandidateCreationBudget) ([]nextwire.Edit, [][]byte, error) {
	edits := make([]nextwire.Edit, 0, len(reqs))
	keep := false
	defer func() {
		if !keep {
			clearHistoricalFixtureEditsForTest(edits)
		}
	}()
	var chunks [][]byte
	for i := range reqs {
		var creation nextwire.Creation
		creation.Anchor = a.ref
		if _, err := rand.Read(creation.Nonce[:]); err != nil {
			return nil, nil, err
		}
		value, raw, err := candidateAuthorMaterial(ctx, a, &reqs[i], b)
		if err != nil {
			return nil, nil, err
		}
		edits = append(edits, nextwire.Edit{Artifact: nextwire.CreatedArtifactID(creation), Create: &creation, Observed: []nextwire.VersionID{}, Value: value})
		chunks = append(chunks, raw...)
	}
	if len(chunks) != 2 || edits[1].Value.Material.Blob == nil {
		return nil, nil, ErrReference
	}
	keep = true
	return edits, chunks, nil
}
func historicalFixtureVariantForTest(edits []nextwire.Edit, chunks [][]byte, kind HistoricalMaterialFixtureKindForTest, b CandidateCreationBudget) ([]nextwire.Edit, [][]byte, error) {
	out := slices.Clone(edits)
	objects := slices.Clone(chunks)
	value := *out[1].Value
	blob := *value.Material.Blob
	blob.Chunks = slices.Clone(blob.Chunks)
	value.Material.Blob = &blob
	out[1].Value = &value
	switch kind {
	case HistoricalMaterialGoodForTest:
	case HistoricalMaterialWrongOrderForTest:
		blob.Chunks[0], blob.Chunks[1] = blob.Chunks[1], blob.Chunks[0]
	case HistoricalMaterialWrongDigestForTest:
		blob.SHA256[0] ^= 1
	case HistoricalMaterialWrongSizeForTest:
		blob.Size++
	case HistoricalMaterialWrongAEADForTest:
		pack, _, err := nextwire.DecodePack(objects[1], b.Fixture.MaxPackBytes)
		if err != nil || pack.Content != nextwire.Material || len(pack.Payload) == 0 {
			return nil, nil, ErrReference
		}
		payload := bytes.Clone(pack.Payload)
		payload[len(payload)-1] ^= 1
		raw, id, err := nextwire.EncodePack(pack.Workspace, pack.Scope, pack.Content, payload, b.Fixture.MaxPackBytes)
		if err != nil {
			return nil, nil, err
		}
		objects[1] = raw
		blob.Chunks[1] = id
	default:
		return nil, nil, artifact.ErrInvalid
	}
	return out, objects, nil
}
func sealHistoricalFixtureEditsForTest(ctx context.Context, s *candidateAuthenticatedScope, card *nextwire.DeviceCard, signer signing.Signer, edits []nextwire.Edit, chunks [][]byte, kind HistoricalMaterialFixtureKindForTest, b CandidateCreationBudget) (*HistoricalMaterialFixturePlanForTest, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	a := s.trust.anchor
	plain, err := nextwire.EncodeChangesPayload(&nextwire.ChangesPayload{ObservedAnchor: a.ref, Edits: edits}, b.Fixture.Payload)
	if err != nil {
		return nil, err
	}
	defer clear(plain)
	changes, id, err := nextcandidate.SealPack(a.body.Workspace, a.body.Scope, nextwire.Changes, s.key, plain, b.Fixture.Payload.MaxBytes, b.Fixture.MaxPackBytes)
	if err != nil {
		return nil, err
	}
	body, _, err := nextwire.EncodeCommitBody(a.body.Workspace, a.body.Scope, a.ref, s.trust.device, id, b.Fixture.MaxRecordBytes)
	if err != nil {
		return nil, err
	}
	sig, err := nextwire.SignStatement(nextwire.CommitStatement, body, card, signer, b.Fixture.MaxRecordBytes)
	if err != nil {
		return nil, err
	}
	wire, ref, err := nextwire.EncodeCommitEnvelope(body, sig, b.Fixture.MaxRecordBytes)
	if err != nil {
		return nil, err
	}
	bundle := CandidateFixtureBundle{Role: CandidateFixtureCommitRoot, Owner: ref, Objects: append([][]byte{wire, changes}, chunks...)}
	_, locs, err := BuildCandidateFixtureReader([]CandidateFixtureBundle{bundle}, CandidateFixtureReaderBudget{MaxRoots: 1, MaxObjects: b.MaxChunks + 2, MaxBytes: b.MaxPlanBytes})
	if err != nil {
		return nil, err
	}
	versions := make([]nextwire.VersionID, 0, len(edits))
	for _, e := range edits {
		versions = append(versions, nextwire.VersionID{Artifact: e.Artifact, Commit: ref.Statement})
	}
	return &HistoricalMaterialFixturePlanForTest{Kind: kind, Bundle: bundle, Locator: locs[0], Versions: versions}, nil
}
