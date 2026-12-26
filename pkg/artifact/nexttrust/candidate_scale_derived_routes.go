package nexttrust

import (
	"context"
	"crypto/sha256"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
)

// Derive a local retained-owner hint map from the exact current prior
// root's actual verified descriptor index and its already checked
// inherited hints, never from a global list/search or user assertion.
// It deliberately retains unused historical hints within its bounded
// local profile; a durable authenticated owner directory/GC remains
// a separate protocol design. Each subsequent required object is still
// independently fetched and verified by pending/publication proofs.
func candidateDeriveScaleDeviceRoutes(ctx context.Context, base *CandidateDeltaFixtureReader, prior *candidateScaleAuthorityReceipt, introduced map[nextwire.ObjectID]bool, limit int) (CandidateScaleRetainedRoutes, error) {
	if !prior.valid() || base == nil || limit < 0 || limit > 8192 {
		return nil, artifact.ErrInvalid
	}
	if err := candidateValidateScaleRoutes(base, prior, nil); err != nil {
		return nil, err
	}
	loc := prior.cut.Anchor
	binding, ok := base.byFull[loc]
	if !ok || binding.Owned != loc {
		return nil, ErrReference
	}
	manifest, ok := base.source.bindings[loc]
	if !ok {
		return nil, ErrReference
	}
	desc, err := candidateFetchOCIManifest(ctx, base.source.transport, &loc, manifest, base.source.budget)
	if err != nil {
		return nil, err
	}
	out := make(CandidateScaleRetainedRoutes, min(limit, len(desc)+len(binding.Retained)))
	for id := range binding.Retained {
		owner := binding.Retained[id]
		if _, exists := desc[id]; exists {
			return nil, ErrReference
		}
		if introduced[id] {
			continue
		}
		if len(out) >= limit {
			return nil, nextwire.ErrPayloadBudget
		}
		out[id] = owner
	}
	for id := range desc {
		if introduced[id] {
			continue
		}
		if len(out) >= limit {
			return nil, nextwire.ErrPayloadBudget
		}
		out[id] = loc
	}
	return out, nil
}

func DeriveCandidateScaleDevicePlanRoutes(ctx context.Context, base *CandidateDeltaFixtureReader, prior *CandidateScaleAuthorityReceipt, plan *CandidateCutPlan, limit int) (CandidateScaleRetainedRoutes, error) {
	if !prior.valid() || plan == nil || len(plan.Bundles) != 3 {
		return nil, artifact.ErrInvalid
	}
	control := &plan.Bundles[0]
	if control.Role != CandidateFixtureAnchorControl || control.Owner != plan.Cut.Anchor.Owner {
		return nil, ErrReference
	}
	ids := make(map[nextwire.ObjectID]bool, len(control.Objects))
	if len(control.Objects) > 4096 {
		return nil, nextwire.ErrPayloadBudget
	}
	for _, raw := range control.Objects {
		id := nextwire.ObjectID(sha256.Sum256(raw))
		if ids[id] {
			return nil, ErrCandidateIssuanceInventory
		}
		ids[id] = true
	}
	return candidateDeriveScaleDeviceRoutes(ctx, base, prior.proof, ids, limit)
}

func DeriveCandidateScaleDevicePendingRoutes(ctx context.Context, base *CandidateDeltaFixtureReader, prior *CandidateScaleAuthorityReceipt, input *CandidateScaleDeviceAdmissionInput, pending *CandidateIssuance, limit int) (CandidateScaleRetainedRoutes, error) {
	if !prior.valid() || !input.valid() || pending == nil || pending.reader == nil || pending.body.Prior != prior.proof.value {
		return nil, artifact.ErrInvalid
	}
	if err := candidateCheckPendingSelection(input.intent(), &prior.proof.value, pending); err != nil {
		return nil, err
	}
	root, ok := pending.reader.roots[pending.cut.Anchor]
	if !ok {
		return nil, ErrReference
	}
	ids := make(map[nextwire.ObjectID]bool, len(root.objects))
	for id := range root.objects {
		ids[id] = true
	}
	return candidateDeriveScaleDeviceRoutes(ctx, base, prior.proof, ids, limit)
}

// DeriveCandidateScalePublishedRoutes is the cold readback counterpart.
// The already declared exact new control manifest supplies introduced IDs;
// the prior verified owner manifests supply retained hints. These hints
// are NOT acceptance: VerifyCandidatePublishedScale* must immediately
// verify the actual linked signed successor and exact used inventory.
func DeriveCandidateScalePublishedRoutes(ctx context.Context, base *CandidateDeltaFixtureReader, prior *CandidateScaleAuthorityReceipt, cut *CandidateFixtureCut, limit int) (CandidateScaleRetainedRoutes, error) {
	if base == nil || base.source == nil || !prior.valid() || limit < 0 || limit > 8192 || cut == nil || cut.Anchor.Role != CandidateFixtureAnchorControl || cut.Anchor.Owner == prior.proof.value.Anchor {
		return nil, artifact.ErrInvalid
	}
	loc := cut.Anchor
	manifest, ok := base.source.bindings[loc]
	if !ok {
		return nil, ErrReference
	}
	desc, err := candidateFetchOCIManifest(ctx, base.source.transport, &loc, manifest, base.source.budget)
	if err != nil {
		return nil, err
	}
	if len(desc) > 4096 {
		return nil, nextwire.ErrPayloadBudget
	}
	ids := make(map[nextwire.ObjectID]bool, len(desc))
	for id := range desc {
		ids[id] = true
	}
	return candidateDeriveScaleDeviceRoutes(ctx, base, prior.proof, ids, limit)
}
