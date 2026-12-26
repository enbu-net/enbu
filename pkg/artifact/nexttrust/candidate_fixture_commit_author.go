package nexttrust

import (
	"context"
	"crypto/rand"
	"slices"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/internal/nextcandidate"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
	"github.com/enbu-net/enbu/pkg/secretmem"
	"github.com/enbu-net/enbu/pkg/signing"
)

// CandidateCreationInput prepares one fresh artifact from caller-owned
// plaintext. Blob mode splits material into fixed 4MiB chunks; inline
// mode encrypts bytes directly inside Changes. Neither permits a
// caller-supplied key, existing artifact ID or author assertion.
type CandidateCreationInput struct {
	Metadata nextwire.Metadata
	Data     []byte
	Blob     bool
}
type CandidateCreationBudget struct {
	Fixture                                   CandidateFixtureBudget
	MaxMaterialBytes, MaxChunks, MaxPlanBytes int
}
type CandidateCreationPlan struct {
	Version nextwire.VersionID
	Commit  nextwire.RecordRef
	Locator CandidateFixtureLocator
	Bundle  CandidateFixtureBundle
}

// PrepareCandidateFixtureCreation is local-only, for an actually
// verified initial scope/recipient and writer signer. It returns only
// ciphertext/public signed bytes and exact content locators. It does
// not publish, persist, mutate pins, or authorize an arbitrary live
// caller-provided context.
func PrepareCandidateFixtureCreation(ctx context.Context, source *CandidateFixtureReader, in *CandidateFixtureInput, signer signing.Signer, req *CandidateCreationInput, b CandidateCreationBudget) (*CandidateCreationPlan, error) {
	if source == nil || in == nil || signer == nil || req == nil || in.Identity == nil || in.PathMode > CandidateFixturePositionalIndexedPath || len(in.Commits) != 0 || in.Cut != nil || len(in.MaterialReads) != 0 {
		return nil, artifact.ErrInvalid
	}
	if b.MaxMaterialBytes < 0 || len(req.Data) > b.MaxMaterialBytes || b.MaxChunks < 0 || b.MaxChunks > 4096 || b.MaxPlanBytes <= 0 || len(req.Data) > b.MaxPlanBytes {
		return nil, nextwire.ErrPayloadBudget
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return secretmem.Run(func() (*CandidateCreationPlan, error) {
		return prepareCandidateCreation(ctx, source, in, signer, req, b)
	})
}
func prepareCandidateCreation(ctx context.Context, source *CandidateFixtureReader, in *CandidateFixtureInput, signer signing.Signer, req *CandidateCreationInput, b CandidateCreationBudget) (*CandidateCreationPlan, error) {
	reader, err := source.candidateOperation()
	if err != nil {
		return nil, err
	}
	trust, err := checkCandidateInitialTrust(ctx, reader, in, b.Fixture)
	if err != nil {
		return nil, err
	}
	s, err := candidateOpenScope(ctx, reader, trust, in.Identity, b.Fixture)
	if err != nil {
		return nil, err
	}
	defer s.close()
	role := s.roles[in.Device]
	if role == nil || !slices.Contains(role.person.Rights, nextwire.WriteRight) || !signer.Public().Equal(role.card.Key) {
		return nil, artifact.ErrAuthority
	}
	snap, err := candidateSnapshot(ctx, reader, s, trust.anchor, &in.Snapshot, b.Fixture)
	if err != nil {
		return nil, err
	}
	if len(snap.candidates) != 0 {
		return nil, ErrHandoverUnsupported
	}
	return candidateAuthorCreation(ctx, s, role.card, signer, req, b)
}
func candidateAuthorCreation(ctx context.Context, s *candidateAuthenticatedScope, card *nextwire.DeviceCard, signer signing.Signer, req *CandidateCreationInput, b CandidateCreationBudget) (*CandidateCreationPlan, error) {
	var creation nextwire.Creation
	a := s.trust.anchor
	creation.Anchor = a.ref
	if _, err := rand.Read(creation.Nonce[:]); err != nil {
		return nil, err
	}
	id := nextwire.CreatedArtifactID(creation)
	return candidateAuthorSingleEdit(ctx, s, card, signer, req, b, id, &creation, []nextwire.VersionID{})
}
func candidateAuthorSingleEdit(ctx context.Context, s *candidateAuthenticatedScope, card *nextwire.DeviceCard, signer signing.Signer, req *CandidateCreationInput, b CandidateCreationBudget, id nextwire.ArtifactID, creation *nextwire.Creation, observed []nextwire.VersionID) (*CandidateCreationPlan, error) {
	a := s.trust.anchor
	value, chunks, err := candidateAuthorMaterial(ctx, a, req, b)
	if err != nil {
		return nil, err
	}
	defer func() {
		clear(value.Material.Inline)
		if value.Material.Blob != nil {
			clear(value.Material.Blob.DEK)
		}
	}()
	ch := &nextwire.ChangesPayload{ObservedAnchor: a.ref, Edits: []nextwire.Edit{{Artifact: id, Create: creation, Observed: observed, Value: value}}}
	plain, err := nextwire.EncodeChangesPayload(ch, b.Fixture.Payload)
	if err != nil {
		return nil, err
	}
	defer clear(plain)
	changes, changesID, err := nextcandidate.SealPack(a.body.Workspace, a.body.Scope, nextwire.Changes, s.key, plain, b.Fixture.Payload.MaxBytes, b.Fixture.MaxPackBytes)
	if err != nil {
		return nil, err
	}
	body, _, err := nextwire.EncodeCommitBody(a.body.Workspace, a.body.Scope, a.ref, s.trust.device, changesID, b.Fixture.MaxRecordBytes)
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
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	bundle := CandidateFixtureBundle{Role: CandidateFixtureCommitRoot, Owner: ref, Objects: append([][]byte{wire, changes}, chunks...)}
	_, locs, err := BuildCandidateFixtureReader([]CandidateFixtureBundle{bundle}, CandidateFixtureReaderBudget{MaxRoots: 1, MaxObjects: b.MaxChunks + 2, MaxBytes: b.MaxPlanBytes})
	if err != nil {
		return nil, err
	}
	return &CandidateCreationPlan{Version: nextwire.VersionID{Artifact: id, Commit: ref.Statement}, Commit: ref, Locator: locs[0], Bundle: bundle}, nil
}
