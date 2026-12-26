package nexttrust

import (
	"context"
	"slices"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
	"github.com/enbu-net/enbu/pkg/secretmem"
	"github.com/enbu-net/enbu/pkg/signing"
)

// PrepareHistoricalObservedFixturesForTest constructs a local signed
// dependency series under the actual current scope. The third Commit
// is deliberately pending as a whole (one missing dependency) and
// the fourth is an un-applied multi-edit source referring to outputs
// of the first and third as well as actual Snapshot versions. The
// fifth is an independent current competitor of the first update.
func PrepareHistoricalObservedFixturesForTest(ctx context.Context, source *CandidateDeltaFixtureReader, w *HistoricalControlWitnessForTest, initial *CandidateFixtureInput, current *CandidateScaleAuthorityReceipt, signer signing.Signer, baseA, baseB nextwire.VersionID, req *CandidateCreationInput, b CandidateCreationBudget) ([]HistoricalMaterialFixturePlanForTest, error) {
	if signer == nil || req == nil || req.Blob || baseA.Artifact == baseB.Artifact || b.MaxMaterialBytes < 0 || len(req.Data) > b.MaxMaterialBytes || b.MaxPlanBytes <= 0 || len(req.Data) > b.MaxPlanBytes {
		return nil, artifact.ErrInvalid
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
		foundA, foundB := false, false
		for _, c := range snap.candidates {
			if c.Value == nil {
				continue
			}
			foundA = foundA || c.Version == baseA
			foundB = foundB || c.Version == baseB
		}
		if !foundA || !foundB {
			return nil, ErrReference
		}
		makePlan := func(deps [][]nextwire.VersionID, input *CandidateCreationInput) (*HistoricalMaterialFixturePlanForTest, error) {
			edits := make([]nextwire.Edit, 0, len(deps))
			defer func() { clearHistoricalFixtureEditsForTest(edits) }()
			for _, observed := range deps {
				value, chunks, e := candidateAuthorMaterial(ctx, anchor, input, b)
				if e != nil {
					return nil, e
				}
				if len(chunks) != 0 {
					return nil, ErrReference
				}
				edits = append(edits, nextwire.Edit{Artifact: observed[0].Artifact, Observed: observed, Value: value})
			}
			return sealHistoricalFixtureEditsForTest(ctx, scope, role.card, signer, edits, nil, HistoricalMaterialGoodForTest, b)
		}
		one, e := makePlan([][]nextwire.VersionID{{baseA}}, req)
		if e != nil {
			return nil, e
		}
		two, e := makePlan([][]nextwire.VersionID{{one.Versions[0]}}, req)
		if e != nil {
			return nil, e
		}
		ghost := baseB
		ghost.Commit[0] ^= 1
		pending, e := makePlan([][]nextwire.VersionID{{baseA}, {ghost}}, req)
		if e != nil {
			return nil, e
		}
		late, e := makePlan([][]nextwire.VersionID{{baseA, one.Versions[0], pending.Versions[0]}, {baseB, pending.Versions[1]}}, req)
		if e != nil {
			return nil, e
		}
		competing := *req
		competing.Data = []byte("synthetic competing direct update")
		if len(competing.Data) > b.MaxMaterialBytes || len(competing.Data) > b.MaxPlanBytes {
			return nil, nextwire.ErrPayloadBudget
		}
		third, e := makePlan([][]nextwire.VersionID{{baseA}}, &competing)
		if e != nil {
			return nil, e
		}
		return []HistoricalMaterialFixturePlanForTest{*one, *two, *pending, *late, *third}, nil
	})
}

// PrepareHistoricalObservedSecondCreationForTest prepares a separate
// genuine fresh creation under an actually checked nonempty scale
// Snapshot, allowing the existing one-Commit admission service to
// seed a second artifact without broadening its cut contract.
func PrepareHistoricalObservedSecondCreationForTest(ctx context.Context, source *CandidateDeltaFixtureReader, w *HistoricalControlWitnessForTest, initial *CandidateFixtureInput, current *CandidateScaleAuthorityReceipt, signer signing.Signer, req *CandidateCreationInput, b CandidateCreationBudget) (*CandidateCreationPlan, error) {
	if signer == nil || req == nil || req.Blob || b.MaxMaterialBytes < 0 || len(req.Data) > b.MaxMaterialBytes || b.MaxPlanBytes <= 0 || len(req.Data) > b.MaxPlanBytes {
		return nil, artifact.ErrInvalid
	}
	return secretmem.Run(func() (*CandidateCreationPlan, error) {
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
		if len(snap.candidates) != 1 || snap.candidates[0].Value == nil {
			return nil, ErrHandoverUnsupported
		}
		return candidateAuthorCreation(ctx, scope, role.card, signer, req, b)
	})
}
