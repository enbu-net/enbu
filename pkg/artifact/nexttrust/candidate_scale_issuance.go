package nexttrust

import (
	"context"
	"maps"
	"sync"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
	"github.com/enbu-net/enbu/pkg/secretmem"
)

// PrepareCandidateScaleAdmissionIssuance verifies every exact authored
// pending object independently before staging. Explicit retained owner
// hints are not authority proofs; each is bound to an independently
// verified prior Anchor and strict actual OCI object ownership. The
// original explicit Join approval remains in memory, not pending bytes.
func PrepareCandidateScaleAdmissionIssuance(ctx context.Context, base *CandidateDeltaFixtureReader, initial *CandidateFixtureInput, prior *CandidateScaleAuthorityReceipt, input *CandidateScaleAdmissionInput, plan *CandidateCutPlan, retained map[nextwire.ObjectID]CandidateFixtureLocator, b CandidateFixtureBudget, limit int) (*VerifiedCandidateIssuance, error) {
	if !prior.valid() || input == nil {
		return nil, artifact.ErrInvalid
	}
	if err := candidateScaleAdmissionCommitCount(len(input.Commits), false, b.Replay); err != nil {
		return nil, err
	}
	pending, err := encodeCandidateIssuanceValue(plan, &prior.proof.value, limit, candidateScaleIssuanceKind, 3)
	if err != nil {
		return nil, err
	}
	return VerifyRecoveredCandidateScaleAdmissionIssuance(ctx, base, initial, prior, input, pending, retained, b)
}
func VerifyRecoveredCandidateScaleAdmissionIssuance(ctx context.Context, base *CandidateDeltaFixtureReader, initial *CandidateFixtureInput, prior *CandidateScaleAuthorityReceipt, input *CandidateScaleAdmissionInput, pending *CandidateIssuance, retained map[nextwire.ObjectID]CandidateFixtureLocator, b CandidateFixtureBudget) (*VerifiedCandidateIssuance, error) {
	if input == nil {
		return nil, artifact.ErrInvalid
	}
	if err := candidateScaleAdmissionCommitCount(len(input.Commits), false, b.Replay); err != nil {
		return nil, err
	}
	return verifyRecoveredCandidateScaleIssuance(ctx, base, initial, prior, input.intent(), pending, retained, b)
}
func verifyRecoveredCandidateScaleIssuance(ctx context.Context, base *CandidateDeltaFixtureReader, initial *CandidateFixtureInput, prior *CandidateScaleAuthorityReceipt, input *candidateScaleAdmissionIntent, pending *CandidateIssuance, retained map[nextwire.ObjectID]CandidateFixtureLocator, b CandidateFixtureBudget) (*VerifiedCandidateIssuance, error) {
	if base == nil || initial == nil || !prior.valid() || input == nil || pending == nil || pending.reader == nil || pending.body.Prior != prior.proof.value {
		return nil, artifact.ErrInvalid
	}
	if err := candidateScaleAdmissionCommitBudget(input, b.Replay); err != nil {
		return nil, err
	}
	if err := candidateCheckPendingSelection(input, &prior.proof.value, pending); err != nil {
		return nil, err
	}
	return candidateVerifyPendingScale(ctx, base, initial, prior, pending, retained, b, func(reader candidateObjectReader, old *candidateMembershipContext) (*candidateMembershipContext, error) {
		return candidateCheckScaleAdmission(ctx, reader, old, initial, input, &pending.cut, b)
	})
}
func candidateVerifyPendingScale(ctx context.Context, base *CandidateDeltaFixtureReader, initial *CandidateFixtureInput, prior *CandidateScaleAuthorityReceipt, pending *CandidateIssuance, retained map[nextwire.ObjectID]CandidateFixtureLocator, b CandidateFixtureBudget, check func(candidateObjectReader, *candidateMembershipContext) (*candidateMembershipContext, error)) (*VerifiedCandidateIssuance, error) {
	if base == nil || initial == nil || !prior.valid() || pending == nil || pending.reader == nil || pending.body.Prior != prior.proof.value || check == nil {
		return nil, artifact.ErrInvalid
	}
	if len(retained) > 8192 {
		return nil, nextwire.ErrPayloadBudget
	}
	if err := candidateValidateScaleRoutes(base, prior.proof, nil); err != nil {
		return nil, err
	}
	retained = maps.Clone(retained)
	owners := candidateScaleOwnerMap(prior.proof)
	for id := range retained {
		owner := retained[id]
		if owners[owner.Owner] != owner {
			return nil, ErrReference
		}
	}
	return secretmem.Run(func() (*VerifiedCandidateIssuance, error) {
		verified := maps.Clone(prior.proof.verified)
		r, err := base.candidateSeriesOperation(verified)
		if err != nil {
			return nil, err
		}
		old, err := candidateReopenScaleAuthorityReceipt(ctx, r, initial, prior.proof, b)
		if err != nil {
			return nil, err
		}
		defer old.scope.close()
		delta, ok := r.(*candidateDeltaSession)
		if !ok {
			return nil, artifact.ErrInvalid
		}
		audit := &candidateScalePendingAuditReader{base: delta, pending: pending.reader, anchor: pending.cut.Anchor, retained: retained, prior: old.scope.trust.anchor, priorOwners: owners, seen: make(map[CandidateFixtureLocator]map[nextwire.ObjectID]bool)}
		next, err := check(audit, old)
		if err != nil {
			return nil, err
		}
		defer next.scope.close()
		if next.scope.trust.anchor.ref != pending.body.Next.Anchor {
			return nil, ErrReference
		}
		for loc, root := range pending.reader.roots {
			if len(root.objects) != len(audit.seen[loc]) {
				return nil, ErrCandidateIssuanceInventory
			}
		}
		// Pending bytes are not remote publication and cannot create a pin.
		return &VerifiedCandidateIssuance{issuance: pending}, nil
	})
}

type candidateScalePendingAuditReader struct {
	seenMu      sync.Mutex
	base        *candidateDeltaSession
	pending     *CandidateFixtureReader
	anchor      CandidateFixtureLocator
	retained    map[nextwire.ObjectID]CandidateFixtureLocator
	prior       *AnchorProof
	priorOwners map[nextwire.RecordRef]CandidateFixtureLocator
	seen        map[CandidateFixtureLocator]map[nextwire.ObjectID]bool
}

func (r *candidateScalePendingAuditReader) Get(ctx context.Context, loc *CandidateFixtureLocator, id nextwire.ObjectID, budget int) ([]byte, error) {
	if loc == nil {
		return nil, artifact.ErrInvalid
	}
	root, ok := r.pending.roots[*loc]
	if !ok {
		return r.base.Get(ctx, loc, id, budget)
	}
	if _, ok := root.objects[id]; ok {
		raw, err := r.pending.Get(ctx, loc, id, budget)
		if err != nil {
			return nil, err
		}
		r.seenMu.Lock()
		defer r.seenMu.Unlock()
		if r.seen[*loc] == nil {
			r.seen[*loc] = make(map[nextwire.ObjectID]bool)
		}
		r.seen[*loc][id] = true
		return raw, nil
	}
	if *loc != r.anchor {
		return nil, ErrFixtureObjectMissing
	}
	owner, ok := r.retained[id]
	if !ok {
		return nil, ErrFixtureObjectMissing
	}
	proof := r.base.verified[owner.Owner]
	if r.priorOwners[owner.Owner] != owner || !sameTerm(proof, r.prior) || proof.body.Seq > r.prior.body.Seq || proof.ref != owner.Owner || candidateOwner(&owner, owner.Owner, CandidateFixtureAnchorControl) != nil || owner.Root != fixtureRootAddress(owner.Role, owner.Owner) {
		return nil, ErrReference
	}
	// Not the delta session: the explicit prior owner itself must
	// actually contain this object. No recursive route or global search.
	return r.base.reader.Get(ctx, &owner, id, budget)
}

func (r *candidateScalePendingAuditReader) candidateCanBatch() bool {
	return r != nil && r.base != nil && r.base.candidateCanBatch() && r.pending != nil && r.pending.candidateCanBatch()
}
func (r *candidateScalePendingAuditReader) candidateBatch(ctx context.Context, loc *CandidateFixtureLocator, ids []nextwire.ObjectID, maxBytes int) ([][]byte, error) {
	if !r.candidateCanBatch() {
		return nil, ErrHandoverUnsupported
	}
	return candidateParallelObjects(ctx, r, loc, ids, maxBytes)
}
