package nexttrust

import (
	"math"
	"slices"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
)

type ReplayAuditObservation uint8

const (
	ReplayAuditUnknown ReplayAuditObservation = iota
	ReplayAuditDifferentCoverageSet
	ReplayAuditMatchingSuppliedView
	ReplayAuditDifferentSuppliedView
	ReplayAuditNeedsTransitionEvidence
)

// ObserveSuppliedReplayAudit compares one exact successor cut's supplied
// covered set to all whole-Commits in the pure replay, then its signed
// audit digest to the supplied pre-transition candidate view/key. This
// is not a claim that the supplied inputs were authorized/decrypted or
// that a mismatch proves a malicious/corrupt cut. Cuts can legitimately
// drop sole old tombstones, adjust merge bases, and certify display
// authors; missing transition evidence is classified explicitly. A
// reader that did not apply the cut's exact covered set cannot audit it
// by comparing a different local set. No receipt deletion or pin update.
func ObserveSuppliedReplayAudit(replay *SuppliedReplayResult, cut *AnchorProof, delta *UnauthenticatedCoverageDelta, scopeKey []byte, budget nextwire.PayloadBudget) (ReplayAuditObservation, error) {
	if !replay.valid() || !cut.valid() || !delta.valid() || len(scopeKey) == 0 {
		return ReplayAuditUnknown, artifact.ErrInvalid
	}
	if delta.cut.ref != cut.ref || cut.body.Previous == nil || *cut.body.Previous != replay.anchor.ref {
		return ReplayAuditUnknown, ErrReference
	}
	if !sameTerm(replay.anchor, cut) || replay.anchor.body.Seq == math.MaxUint64 || cut.body.Seq != replay.anchor.body.Seq+1 {
		return ReplayAuditUnknown, ErrLink
	}
	if !slices.Equal(replay.applied, delta.delta.Covered) {
		return ReplayAuditDifferentCoverageSet, nil
	}
	digest, err := nextwire.SuppliedSnapshotDigest(replay.live, cut.body.Scope, scopeKey, budget)
	if err != nil {
		return ReplayAuditUnknown, err
	}
	if digest == cut.body.SnapshotDigest {
		return ReplayAuditMatchingSuppliedView, nil
	}
	if replay.transitionEvidenceNeeded || len(delta.delta.Handles) > 0 {
		return ReplayAuditNeedsTransitionEvidence, nil
	}
	return ReplayAuditDifferentSuppliedView, nil
}
