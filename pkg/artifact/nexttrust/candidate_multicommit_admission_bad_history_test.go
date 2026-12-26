package nexttrust

import (
	"context"
	"crypto/sha256"
	"maps"
	"slices"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/internal/nextcandidate"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
	"github.com/enbu-net/enbu/pkg/secretmem"
	"github.com/enbu-net/enbu/pkg/signing"
)

// IncorrectMultiScaleHistoryForTest changes only the encrypted display
// summary and its index/Anchor references, using real old/new keys from
// independently opened selected pending scope. Synthetic bad summary is
// re-signed by the actual test authority. No publication, pin or key
// exposure. Valid data Snapshot/Coverage bytes remain unchanged.
func IncorrectMultiScaleHistoryForTest(ctx context.Context, source *CandidateDeltaFixtureReader, initial *CandidateFixtureInput, current *CandidateScaleAuthorityReceipt, valid *CandidateCutPlan, retained map[nextwire.ObjectID]CandidateFixtureLocator, signer signing.Signer, b CandidateFirstCutBudget) (*CandidateCutPlan, error) {
	if source == nil || initial == nil || !current.valid() || valid == nil || signer == nil {
		return nil, artifact.ErrInvalid
	}
	return secretmem.Run(func() (*CandidateCutPlan, error) {
		p := current.proof
		verified := maps.Clone(p.verified)
		r, err := source.candidateSeriesOperation(verified)
		if err != nil {
			return nil, err
		}
		old, err := candidateReopenScaleAuthorityReceipt(ctx, r, initial, p, b.Fixture)
		if err != nil {
			return nil, err
		}
		defer old.scope.close()
		delta, ok := r.(*candidateDeltaSession)
		if !ok {
			return nil, artifact.ErrInvalid
		}
		pending, err := encodeCandidateIssuanceValue(valid, &p.value, 16<<20, candidateScaleIssuanceKind, 3)
		if err != nil {
			return nil, err
		}
		audit := &candidateScalePendingAuditReader{base: delta, pending: pending.reader, anchor: pending.cut.Anchor, retained: retained, prior: old.scope.trust.anchor, priorOwners: candidateScaleOwnerMap(p), seen: make(map[CandidateFixtureLocator]map[nextwire.ObjectID]bool)}
		proof, err := candidateReadExactSuccessor(ctx, audit, old.scope, &valid.Cut.Anchor, b.Fixture)
		if err != nil {
			return nil, err
		}
		rt := candidateTransitionTrust(old.scope.trust, proof, &valid.Cut.Anchor, old.scope.trust.device)
		now, err := candidateOpenTransitionScope(ctx, audit, rt, initial.Identity, b.Fixture)
		if err != nil {
			return nil, err
		}
		defer now.close()
		ids, _, err := candidateMembershipHistoryIndex(ctx, audit, now, &valid.Cut.Snapshot, b.Fixture)
		if err != nil {
			return nil, err
		}
		if len(ids) == 0 {
			return nil, ErrCandidateHistoryMismatch
		}
		oldPage := ids[len(ids)-1]
		page, err := candidateFetchPack(ctx, audit, &valid.Cut.Snapshot, proof, oldPage, nextwire.HistoryPage, b.Fixture.MaxPackBytes)
		if err != nil {
			return nil, err
		}
		limit := min(b.Fixture.Payload.MaxBytes, candidateHistoryPageBytes)
		plain, err := candidateOpenPack(page, old.scope.key, limit)
		if err != nil {
			return nil, err
		}
		defer clear(plain)
		var history candidateFirstHistoryPage
		if err = artifact.DecodeBounded(plain, &history, limit); err != nil {
			return nil, err
		}
		if len(history.Groups) < 2 {
			return nil, ErrCandidateHistoryMismatch
		}
		history.Groups[0].EditCount++
		return resignIncorrectMultiScaleHistoryForTest(ctx, old.scope, now, proof, valid, ids, oldPage, &history, signer, b)
	})
}
func resignIncorrectMultiScaleHistoryForTest(ctx context.Context, old, now *candidateAuthenticatedScope, proof *AnchorProof, valid *CandidateCutPlan, ids []nextwire.ObjectID, oldPage nextwire.ObjectID, history *candidateFirstHistoryPage, signer signing.Signer, b CandidateFirstCutBudget) (*CandidateCutPlan, error) {
	cut := *proof.body
	limit := min(b.Fixture.Payload.MaxBytes, candidateHistoryPageBytes)
	plain, err := artifact.EncodeBounded(history, limit)
	if err != nil {
		return nil, err
	}
	defer clear(plain)
	page, pageID, err := nextcandidate.SealPack(cut.Workspace, cut.Scope, nextwire.HistoryPage, old.key, plain, limit, b.Fixture.MaxPackBytes)
	if err != nil {
		return nil, err
	}
	ids = slices.Clone(ids)
	ids[len(ids)-1] = pageID
	idx, err := artifact.EncodeBounded(&candidateFirstHistoryIndex{Pages: ids}, b.Fixture.Payload.MaxBytes)
	if err != nil {
		return nil, err
	}
	defer clear(idx)
	index, indexID, err := nextcandidate.SealPack(cut.Workspace, cut.Scope, nextwire.HistoryIndex, now.key, idx, b.Fixture.Payload.MaxBytes, b.Fixture.MaxPackBytes)
	if err != nil {
		return nil, err
	}
	snapshot := slices.Clone(valid.Bundles[1].Objects)
	pages, indices := 0, 0
	for i, raw := range snapshot {
		id := nextwire.ObjectID(sha256.Sum256(raw))
		switch id {
		case oldPage:
			snapshot[i] = page
			pages++
		case cut.History:
			snapshot[i] = index
			indices++
		}
	}
	if pages != 1 || indices != 1 {
		return nil, ErrReference
	}
	cut.History = indexID
	return candidateSealGenericMembership(ctx, old, &cut, valid.Bundles[0].Objects[1:], snapshot, valid.Bundles[2].Objects[0], signer, b)
}
