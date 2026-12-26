package nexttrust

import (
	"context"
	"crypto/rand"
	"slices"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
	"github.com/enbu-net/enbu/pkg/secretmem"
	"github.com/enbu-net/enbu/pkg/signing"
)

// PrepareMultiScaleDirectFixturesForTest creates three genuinely signed
// current direct Commits and one pending negative. M1 edits A plus a
// fresh chunked B; M2 deletes A plus a fresh chunked C; M3 supersedes
// M1's A edit. The two actual introducing blob roots are distinct.
// This test-only author does not publish or mutate pins.
func PrepareMultiScaleDirectFixturesForTest(ctx context.Context, source *CandidateDeltaFixtureReader, w *HistoricalControlWitnessForTest, initial *CandidateFixtureInput, current *CandidateScaleAuthorityReceipt, signer signing.Signer, base nextwire.VersionID, reqs []CandidateCreationInput, b CandidateCreationBudget) ([]HistoricalMaterialFixturePlanForTest, error) {
	if signer == nil || len(reqs) != 4 || reqs[0].Blob || !reqs[1].Blob || !reqs[2].Blob || reqs[3].Blob {
		return nil, artifact.ErrInvalid
	}
	for i := range reqs {
		if b.MaxMaterialBytes < 0 || len(reqs[i].Data) > b.MaxMaterialBytes || b.MaxPlanBytes <= 0 || len(reqs[i].Data) > b.MaxPlanBytes {
			return nil, nextwire.ErrPayloadBudget
		}
	}
	return secretmem.Run(func() ([]HistoricalMaterialFixturePlanForTest, error) {
		a, err := openHistoricalLateAuditForTest(ctx, source, w, initial, current, b.Fixture)
		if err != nil {
			return nil, err
		}
		loc := a.p.cut.Snapshot
		scope, r, anchor, err := a.scoped(ctx, a.p.value.Sequence, loc)
		if err != nil {
			return nil, err
		}
		defer scope.close()
		role := scope.roles[scope.trust.device]
		if role == nil || !slices.Contains(role.person.Rights, nextwire.WriteRight) || !signer.Public().Equal(role.card.Key) {
			return nil, artifact.ErrAuthority
		}
		snap, err := candidateSnapshot(ctx, r, scope, anchor, &loc, b.Fixture)
		if err != nil {
			return nil, err
		}
		defer clearHistoricalBaseSnapshotForTest(snap.candidates)
		found := false
		for _, v := range snap.candidates {
			found = found || v.Version == base && v.Value != nil
		}
		if !found {
			return nil, ErrReference
		}
		return prepareMultiScaleFixtureRecords(ctx, scope, role.card, signer, base, reqs, b)
	})
}
func prepareMultiScaleFixtureRecords(ctx context.Context, scope *candidateAuthenticatedScope, card *nextwire.DeviceCard, signer signing.Signer, base nextwire.VersionID, reqs []CandidateCreationInput, b CandidateCreationBudget) ([]HistoricalMaterialFixturePlanForTest, error) {
	anchor := scope.trust.anchor
	a, _, err := candidateAuthorMaterial(ctx, anchor, &reqs[0], b)
	if err != nil {
		return nil, err
	}
	edits := []nextwire.Edit{{Artifact: base.Artifact, Observed: []nextwire.VersionID{base}, Value: a}}
	defer func() { clearHistoricalFixtureEditsForTest(edits) }()
	bEdit, bChunks, err := makeMultiScaleFixtureCreation(ctx, anchor, &reqs[1], b)
	if err != nil {
		return nil, err
	}
	edits = append(edits, bEdit)
	one, err := sealHistoricalFixtureEditsForTest(ctx, scope, card, signer, edits, bChunks, HistoricalMaterialGoodForTest, b)
	if err != nil {
		return nil, err
	}
	cEdit, cChunks, err := makeMultiScaleFixtureCreation(ctx, anchor, &reqs[2], b)
	if err != nil {
		return nil, err
	}
	other := []nextwire.Edit{{Artifact: base.Artifact, Observed: []nextwire.VersionID{base}}, cEdit}
	defer clearHistoricalFixtureEditsForTest(other)
	two, err := sealHistoricalFixtureEditsForTest(ctx, scope, card, signer, other, cChunks, HistoricalMaterialGoodForTest, b)
	if err != nil {
		return nil, err
	}
	three, err := authorHistoricalBaseFixtureEditForTest(ctx, scope, card, signer, one.Versions[0], &reqs[3], b)
	if err != nil {
		return nil, err
	}
	ghost := base
	ghost.Commit[0] ^= 1
	pending, err := authorHistoricalBaseFixtureEditForTest(ctx, scope, card, signer, ghost, &reqs[3], b)
	if err != nil {
		return nil, err
	}
	return []HistoricalMaterialFixturePlanForTest{*one, *two, *three, *pending}, nil
}
func makeMultiScaleFixtureCreation(ctx context.Context, anchor *AnchorProof, req *CandidateCreationInput, b CandidateCreationBudget) (nextwire.Edit, [][]byte, error) {
	var c nextwire.Creation
	c.Anchor = anchor.ref
	if _, err := rand.Read(c.Nonce[:]); err != nil {
		return nextwire.Edit{}, nil, err
	}
	value, chunks, err := candidateAuthorMaterial(ctx, anchor, req, b)
	if err != nil {
		return nextwire.Edit{}, nil, err
	}
	return nextwire.Edit{Artifact: nextwire.CreatedArtifactID(c), Create: &c, Observed: []nextwire.VersionID{}, Value: value}, chunks, nil
}
