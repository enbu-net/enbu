package nexttrust

import (
	"context"
	"slices"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
	"github.com/enbu-net/enbu/pkg/secretmem"
	"github.com/enbu-net/enbu/pkg/signing"
)

// PrepareOrdinaryScaleFreshFixturesForTest creates synthetic distinct
// direct current opaque-file creations under actually verified
// nonempty scale state. No data is applied or published here.
func PrepareOrdinaryScaleFreshFixturesForTest(ctx context.Context, source *CandidateDeltaFixtureReader, w *HistoricalControlWitnessForTest, initial *CandidateFixtureInput, current *CandidateScaleAuthorityReceipt, signer signing.Signer, reqs []CandidateCreationInput, b CandidateCreationBudget) ([]CandidateCreationPlan, error) {
	if signer == nil || len(reqs) != 2 {
		return nil, artifact.ErrInvalid
	}
	for i := range reqs {
		if reqs[i].Blob || reqs[i].Metadata.Merge != nextwire.MergeOpaque || len(reqs[i].Data) > b.MaxMaterialBytes || len(reqs[i].Data) > b.MaxPlanBytes {
			return nil, artifact.ErrInvalid
		}
	}
	return secretmem.Run(func() ([]CandidateCreationPlan, error) {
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
		if len(snap.candidates) == 0 {
			return nil, ErrHandoverUnsupported
		}
		result := make([]CandidateCreationPlan, 0, len(reqs))
		for i := range reqs {
			p, err := candidateAuthorCreation(ctx, scope, role.card, signer, &reqs[i], b)
			if err != nil {
				return nil, err
			}
			result = append(result, *p)
		}
		return result, nil
	})
}

type OrdinaryScalePageForTest struct {
	Anchor, Horizon  nextwire.RecordRef
	Generation       uint64
	Page             nextwire.ObjectID
	PreviousAudience *nextwire.ObjectID
	HistoryPages     int
	Covered          []nextwire.StatementID
	Live, Tombstones []nextwire.VersionID
	Groups           int
	GroupEdits       map[nextwire.StatementID]uint64
	GroupDetails     map[nextwire.StatementID]MultiScaleHistoryGroupForTest
	Material         []CandidateFixtureMaterialObservation
}

// InspectOrdinaryScalePageForTest independently opens the actual
// published ordinary current Snapshot, current Coverage and history
// page under the unchanged audience key. Selected material identities
// only; no plaintext, keys, durable pin or newest-discovery inference.
func InspectOrdinaryScalePageForTest(ctx context.Context, source *CandidateDeltaFixtureReader, w *HistoricalControlWitnessForTest, initial *CandidateFixtureInput, current *CandidateScaleAuthorityReceipt, versions []nextwire.VersionID, b CandidateFixtureBudget) (*OrdinaryScalePageForTest, error) {
	return secretmem.Run(func() (*OrdinaryScalePageForTest, error) {
		a, err := openHistoricalLateAuditForTest(ctx, source, w, initial, current, b)
		if err != nil {
			return nil, err
		}
		seq := a.p.value.Sequence
		if seq == 0 {
			return nil, ErrReference
		}
		loc := a.p.cut.Snapshot
		now, r, anchor, err := a.scoped(ctx, seq, loc)
		if err != nil {
			return nil, err
		}
		defer now.close()
		prev, err := readHistoricalAnchorForTest(ctx, a.session, a.trust, a.p, seq-1, b)
		if err != nil {
			return nil, err
		}
		want, err := candidateOrdinaryPreservedHorizon(prev)
		if err != nil || anchor.body.Horizon == nil || *anchor.body.Horizon != want || !candidateUnchangedKeys(prev, anchor) {
			return nil, ErrReference
		}
		snap, err := candidateSnapshot(ctx, r, now, anchor, &loc, b)
		if err != nil {
			return nil, err
		}
		defer clearHistoricalBaseSnapshotForTest(snap.candidates)
		out := &OrdinaryScalePageForTest{Anchor: anchor.ref, Horizon: want, Generation: anchor.body.Keys.Generation}
		for _, v := range snap.candidates {
			if v.Value == nil {
				out.Tombstones = append(out.Tombstones, v.Version)
			} else {
				out.Live = append(out.Live, v.Version)
			}
		}
		material := &candidateMaterialContext{reader: r, budget: b.Material}
		for _, id := range versions {
			v := candidateFindVersion(snap.candidates, id)
			if v == nil || v.Value == nil {
				return nil, ErrCandidateMaterialUnavailable
			}
			if material.budget.MaxRequests < 1 {
				return nil, nextwire.ErrPayloadBudget
			}
			material.budget.MaxRequests--
			got, err := material.readSelected(ctx, &CandidateFixtureMaterialRequest{Version: id, Mode: CandidateMaterialFull, Source: CandidateMaterialSuccessorRoot}, &candidateMaterialSource{value: v.Value, anchor: anchor, locator: &loc})
			if err != nil {
				return nil, err
			}
			out.Material = append(out.Material, *got)
		}
		if err = inspectOrdinaryScalePage(ctx, a, now, r, out); err != nil {
			return nil, err
		}
		return out, nil
	})
}
func inspectOrdinaryScalePage(ctx context.Context, a *historicalLateAuditForTest, now *candidateAuthenticatedScope, r *historicalLateReaderForTest, out *OrdinaryScalePageForTest) error {
	loc := a.p.cut.Snapshot
	covRead := *r
	covRead.extra = a.p.cut.Coverage
	cov, err := candidateCutCoverage(ctx, &covRead, now, a.latest, &a.p.cut.Coverage, a.b)
	if err != nil {
		return err
	}
	out.Covered = cov.Covered
	ids, _, err := candidateMembershipHistoryIndex(ctx, r, now, &loc, a.b)
	if err != nil {
		return err
	}
	if len(ids) == 0 {
		return ErrCandidateHistoryMismatch
	}
	out.Page = ids[len(ids)-1]
	out.HistoryPages = len(ids)
	p, err := candidateFetchPack(ctx, r, &loc, a.latest, out.Page, nextwire.HistoryPage, a.b.MaxPackBytes)
	if err != nil {
		return err
	}
	limit := min(a.b.Payload.MaxBytes, candidateHistoryPageBytes)
	plain, err := candidateOpenPack(p, now.key, limit)
	if err != nil {
		return err
	}
	defer clear(plain)
	var page candidateFirstHistoryPage
	if err = artifact.DecodeBounded(plain, &page, limit); err != nil {
		return err
	}
	if page.Seq != a.p.value.Sequence || page.Under != a.p.anchors[a.p.value.Sequence-1] {
		return ErrCandidateHistoryMismatch
	}
	out.PreviousAudience = page.Previous
	out.Groups = len(page.Groups)
	out.GroupEdits = make(map[nextwire.StatementID]uint64, len(page.Groups))
	out.GroupDetails = make(map[nextwire.StatementID]MultiScaleHistoryGroupForTest, len(page.Groups))
	for _, g := range page.Groups {
		if _, dup := out.GroupEdits[g.Commit]; dup || uint64(len(g.Edits)) != g.EditCount {
			return ErrCandidateHistoryMismatch
		}
		out.GroupEdits[g.Commit] = g.EditCount
		detail := MultiScaleHistoryGroupForTest{Commit: g.Commit, Author: g.Author, EditCount: g.EditCount}
		for _, e := range g.Edits {
			detail.Edits = append(detail.Edits, MultiScaleHistoryEditForTest{Artifact: e.Artifact, Operation: e.Operation})
		}
		out.GroupDetails[g.Commit] = detail
	}
	return nil
}

// IncorrectOrdinaryHorizonForTest constructs a correctly signed
// synthetic otherwise unchanged data plan with an impermissibly
// advanced retention horizon, never publishes it.
func IncorrectOrdinaryHorizonForTest(ctx context.Context, source *CandidateDeltaFixtureReader, initial *CandidateFixtureInput, current *CandidateScaleAuthorityReceipt, valid *CandidateCutPlan, signer signing.Signer, b CandidateFirstCutBudget) (*CandidateCutPlan, error) {
	if source == nil || initial == nil || !current.valid() || valid == nil || signer == nil {
		return nil, artifact.ErrInvalid
	}
	return secretmem.Run(func() (*CandidateCutPlan, error) {
		r, err := source.openScaleOperation(current.proof, nil)
		if err != nil {
			return nil, err
		}
		old, err := candidateReopenScaleAuthorityReceipt(ctx, r, initial, current.proof, b.Fixture)
		if err != nil {
			return nil, err
		}
		defer old.scope.close()
		proof, err := CheckAnchor(old.scope.trust.grant, valid.Cut.Anchor.Owner, valid.Bundles[0].Objects[0], old.scope.trust.cardWire, b.Fixture.MaxRecordBytes)
		if err != nil {
			return nil, err
		}
		cut := *proof.body
		prev := old.scope.trust.anchor.ref
		if cut.Horizon == nil || *cut.Horizon == prev {
			return nil, ErrReference
		}
		cut.Horizon = &prev
		return candidateSealGenericMembership(ctx, old.scope, &cut, nil, valid.Bundles[1].Objects, valid.Bundles[2].Objects[0], signer, b)
	})
}
