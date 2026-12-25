package nexttrust

import (
	"bytes"
	"context"
	"maps"
	"reflect"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
	"github.com/enbu-net/enbu/pkg/secretmem"
	"github.com/enbu-net/enbu/pkg/signing"
)

// Test-only actual transition hooks, not production issuance APIs. Both
// steps are authored from the supplied independently checked prior and
// independently verified from actual published OCI before a receipt.
type CandidateLocalAuthorityRemovalForTest struct {
	Device   nextwire.DeviceID
	Approval nextwire.ApprovalID
}

func CandidatePrepareLocalAuthorityRemovalForTest(ctx context.Context, base *CandidateDeltaFixtureReader, initial *CandidateFixtureInput, prior *CandidateScaleAuthorityReceipt, request *CandidateLocalAuthorityRemovalForTest, signer signing.Signer, b CandidateFirstCutBudget) (*CandidateCutPlan, error) {
	if request == nil {
		return nil, artifact.ErrInvalid
	}
	return candidatePrepareLocalAuthorityTransitionForTest(ctx, base, initial, prior, signer, b, func(ctx context.Context, r candidateObjectReader, old *candidateMembershipContext) (*CandidateCutPlan, error) {
		plan, err := candidateAuthorScaleRemoval(ctx, r, old, &candidateScaleRemovalIntent{device: request.Device, approval: request.Approval}, signer, b)
		if err != nil {
			return nil, err
		}
		return &CandidateCutPlan{Cut: plan.Cut, Bundles: plan.Bundles}, nil
	})
}
func CandidatePrepareLocalAuthorityRekeyForTest(ctx context.Context, base *CandidateDeltaFixtureReader, initial *CandidateFixtureInput, prior *CandidateScaleAuthorityReceipt, version nextwire.VersionID, signer signing.Signer, b CandidateFirstCutBudget) (*CandidateCutPlan, error) {
	return candidatePrepareLocalAuthorityTransitionForTest(ctx, base, initial, prior, signer, b, func(ctx context.Context, r candidateObjectReader, old *candidateMembershipContext) (*CandidateCutPlan, error) {
		return candidateAuthorScaleRekey(ctx, r, old, &CandidateMembershipChange{Mode: CandidateMembershipMaterialRekey, RekeyVersions: []nextwire.VersionID{version}}, signer, b)
	})
}
func candidatePrepareLocalAuthorityTransitionForTest(ctx context.Context, base *CandidateDeltaFixtureReader, initial *CandidateFixtureInput, prior *CandidateScaleAuthorityReceipt, signer signing.Signer, b CandidateFirstCutBudget, author func(context.Context, candidateObjectReader, *candidateMembershipContext) (*CandidateCutPlan, error)) (*CandidateCutPlan, error) {
	if base == nil || initial == nil || !prior.valid() || signer == nil {
		return nil, artifact.ErrInvalid
	}
	return secretmem.Run(func() (*CandidateCutPlan, error) {
		reader, err := base.openScaleOperation(prior.proof, nil)
		if err != nil {
			return nil, err
		}
		old, err := candidateReopenScaleAuthorityReceipt(ctx, reader, initial, prior.proof, b.Fixture)
		if err != nil {
			return nil, err
		}
		defer old.scope.close()
		return author(ctx, reader, old)
	})
}
func CandidateVerifyLocalAuthorityRemovalForTest(ctx context.Context, base *CandidateDeltaFixtureReader, initial *CandidateFixtureInput, prior *CandidateScaleAuthorityReceipt, request *CandidateLocalAuthorityRemovalForTest, cut *CandidateFixtureCut, b CandidateFixtureBudget) (*CandidatePinReceipt, *CandidateScaleAuthorityReceipt, error) {
	if request == nil {
		return nil, nil, artifact.ErrInvalid
	}
	return candidateVerifyLocalAuthorityTransitionForTest(ctx, base, initial, prior, cut, b, false, func(ctx context.Context, r candidateObjectReader, old *candidateMembershipContext) (*candidateMembershipContext, error) {
		v, err := candidateCheckScaleRemoval(ctx, r, old, initial, &candidateScaleRemovalIntent{device: request.Device, approval: request.Approval}, cut, b)
		if err != nil {
			return nil, err
		}
		return v.context, nil
	})
}
func CandidateVerifyLocalAuthorityRekeyForTest(ctx context.Context, base *CandidateDeltaFixtureReader, initial *CandidateFixtureInput, prior *CandidateScaleAuthorityReceipt, version nextwire.VersionID, cut *CandidateFixtureCut, b CandidateFixtureBudget) (*CandidatePinReceipt, *CandidateScaleAuthorityReceipt, error) {
	return candidateVerifyLocalAuthorityTransitionForTest(ctx, base, initial, prior, cut, b, true, func(ctx context.Context, r candidateObjectReader, old *candidateMembershipContext) (*candidateMembershipContext, error) {
		return candidateCheckScaleRekey(ctx, r, old, initial, &CandidateMembershipChange{Mode: CandidateMembershipMaterialRekey, RekeyVersions: []nextwire.VersionID{version}}, cut, b)
	})
}
func candidateVerifyLocalAuthorityTransitionForTest(ctx context.Context, base *CandidateDeltaFixtureReader, initial *CandidateFixtureInput, prior *CandidateScaleAuthorityReceipt, cut *CandidateFixtureCut, b CandidateFixtureBudget, refresh bool, verify func(context.Context, candidateObjectReader, *candidateMembershipContext) (*candidateMembershipContext, error)) (*CandidatePinReceipt, *CandidateScaleAuthorityReceipt, error) {
	if base == nil || initial == nil || !prior.valid() || cut == nil {
		return nil, nil, artifact.ErrInvalid
	}
	if err := candidateValidateScaleRoutes(base, prior.proof, &cut.Anchor); err != nil {
		return nil, nil, err
	}
	type result struct {
		pin       *CandidatePinReceipt
		authority *CandidateScaleAuthorityReceipt
	}
	got, err := secretmem.Run(func() (*result, error) {
		verified := maps.Clone(prior.proof.verified)
		reader, err := base.candidateSeriesOperation(verified)
		if err != nil {
			return nil, err
		}
		old, err := candidateReopenScaleAuthorityReceipt(ctx, reader, initial, prior.proof, b)
		if err != nil {
			return nil, err
		}
		defer old.scope.close()
		delta, ok := reader.(*candidateDeltaSession)
		if !ok {
			return nil, artifact.ErrInvalid
		}
		audit := &candidateScalePublishedAuditReader{base: delta, cut: *cut, seen: make(map[CandidateFixtureLocator]map[nextwire.ObjectID]bool)}
		next, err := verify(ctx, audit, old)
		if err != nil {
			return nil, err
		}
		defer next.scope.close()
		if err = audit.complete(); err != nil {
			return nil, err
		}
		verified[next.scope.trust.anchor.ref] = next.scope.trust.anchor
		if refresh {
			// Separate complete current roster verification only after
			// the actual rekey projection has been independently checked.
			if _, err = candidateRefreshScaleInventory(ctx, reader, next, b); err != nil {
				return nil, err
			}
		}
		proof, err := candidateMakeScaleAuthorityReceipt(next, verified, cut)
		if err != nil {
			return nil, err
		}
		pin := &CandidatePinReceipt{proof: candidatePinSuccessor, value: proof.value, prior: prior.proof.value, cut: *cut, scale: proof}
		if !pin.valid() {
			return nil, artifact.ErrInvalid
		}
		return &result{pin: pin, authority: &CandidateScaleAuthorityReceipt{proof: proof}}, nil
	})
	if err != nil {
		return nil, nil, err
	}
	return got.pin, got.authority, nil
}

// Compare the sensitive evidence in-process only. Never export its raw
// values. Actual retired identities and key commitments are not present in
// the enclosing local encrypted baseline in plaintext.
func CandidateCheckLocalAuthorityRecoveredEvidenceForTest(original, restored *CandidateScaleAuthorityReceipt, wire []byte, retired nextwire.DeviceID, pending, ready bool) error {
	if !original.valid() || !restored.valid() {
		return artifact.ErrInvalid
	}
	a, b := original.proof, restored.proof
	if !maps.Equal(a.retired, b.retired) || !b.retired[retired] || !reflect.DeepEqual(a.rekey, b.rekey) || !reflect.DeepEqual(a.history, b.history) || b.rekey.pending() != pending || (b.inventory != nil) != ready || (a.inventory != nil) != ready {
		return ErrCandidateMembershipTransition
	}
	if bytes.Contains(wire, retired[:]) {
		return artifact.ErrInvalid
	}
	if b.rekey == nil {
		return ErrCandidateMembershipTransition
	}
	for key := range b.rekey.usedKeys {
		if bytes.Contains(wire, key[:]) {
			return artifact.ErrInvalid
		}
	}
	return nil
}
