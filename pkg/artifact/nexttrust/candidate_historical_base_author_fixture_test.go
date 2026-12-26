package nexttrust

import (
	"bytes"
	"context"
	"slices"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
	"github.com/enbu-net/enbu/pkg/secretmem"
	"github.com/enbu-net/enbu/pkg/signing"
)

// PrepareHistoricalBaseFixturesForTest selects an actual current
// Snapshot's value, then authors two genuine direct edits using the
// same base. A third signed negative names a different artifact with
// the original statement ID; a fourth has signed exact wire but a
// non-opening Changes pack, and a fifth references that version. No edit is applied or published here.
func PrepareHistoricalBaseFixturesForTest(ctx context.Context, source *CandidateDeltaFixtureReader, w *HistoricalControlWitnessForTest, initial *CandidateFixtureInput, current *CandidateScaleAuthorityReceipt, signer signing.Signer, base nextwire.VersionID, reqs []CandidateCreationInput, b CandidateCreationBudget) ([]HistoricalMaterialFixturePlanForTest, error) {
	if signer == nil || len(reqs) != 2 || b.MaxMaterialBytes < 0 || b.MaxChunks < 0 || b.MaxPlanBytes <= 0 {
		return nil, artifact.ErrInvalid
	}
	for i := range reqs {
		if reqs[i].Blob || len(reqs[i].Data) > b.MaxMaterialBytes || len(reqs[i].Data) > b.MaxPlanBytes {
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
		for _, c := range snap.candidates {
			if c.Version == base && c.Value != nil {
				found = true
				break
			}
		}
		if !found {
			return nil, ErrReference
		}
		result := make([]HistoricalMaterialFixturePlanForTest, 0, 5)
		for i := range 3 {
			v := base
			if i == 2 {
				v.Artifact[0] ^= 1
			}
			p, e := authorHistoricalBaseFixtureEditForTest(ctx, scope, role.card, signer, v, &reqs[i%2], b)
			if e != nil {
				return nil, e
			}
			result = append(result, *p)
		}
		// Test-only wrong-key pack. The signed body and descriptor
		// remain exact; demonstrate authentication failure against
		// actual scope bytes before using the synthetic local root.
		wrongKey := bytes.Clone(scope.key)
		defer clear(wrongKey)
		wrongKey[0] ^= 1
		wrongScope := &candidateAuthenticatedScope{trust: scope.trust, key: wrongKey}
		bad, e := authorHistoricalBaseFixtureEditForTest(ctx, wrongScope, role.card, signer, base, &reqs[0], b)
		if e != nil {
			return nil, e
		}
		pack, _, e := nextwire.DecodePack(bad.Bundle.Objects[1], b.Fixture.MaxPackBytes)
		if e != nil {
			return nil, e
		}
		if plain, openErr := candidateOpenPack(pack, scope.key, b.Fixture.Payload.MaxBytes); openErr == nil {
			clear(plain)
			return nil, ErrReference
		}
		linked, e := authorHistoricalBaseFixtureEditForTest(ctx, scope, role.card, signer, bad.Versions[0], &reqs[1], b)
		if e != nil {
			return nil, e
		}
		result = append(result, *bad, *linked)
		return result, nil
	})
}

func authorHistoricalBaseFixtureEditForTest(ctx context.Context, scope *candidateAuthenticatedScope, card *nextwire.DeviceCard, signer signing.Signer, base nextwire.VersionID, req *CandidateCreationInput, b CandidateCreationBudget) (*HistoricalMaterialFixturePlanForTest, error) {
	value, chunks, err := candidateAuthorMaterial(ctx, scope.trust.anchor, req, b)
	if err != nil {
		return nil, err
	}
	edits := []nextwire.Edit{{Artifact: base.Artifact, Observed: []nextwire.VersionID{base}, Base: &base, Value: value}}
	defer clearHistoricalFixtureEditsForTest(edits)
	return sealHistoricalFixtureEditsForTest(ctx, scope, card, signer, edits, chunks, HistoricalMaterialGoodForTest, b)
}
