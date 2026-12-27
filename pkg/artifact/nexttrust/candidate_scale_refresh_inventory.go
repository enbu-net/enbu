package nexttrust

import (
	"context"

	"github.com/enbu-net/enbu/pkg/artifact"
)

// After actual independently checked removal and material rekey, rebuild
// a complete current roster inventory from the current signed index and
// actual decrypted pages, rather than reusing the old emergency Grant
// commitment or a stale monotonic add-only proof. This is an explicit
// bounded baseline refresh, not an ordinary selected-reader operation.
// A previously removed device's re-admission is deliberately unsupported
// by this candidate until its identity/approval policy is settled.
func candidateRefreshScaleInventory(ctx context.Context, reader candidateObjectReader, old *candidateMembershipContext, b CandidateFixtureBudget) (int, error) {
	if old == nil || old.scope == nil || old.snapshot == nil || old.snapshot.scope != old.scope || old.scope.membership != nil || old.rekey == nil || old.rekey.pending() || len(old.retiredScaleDevices) == 0 || len(old.anchors) == 0 {
		return 0, artifact.ErrInvalid
	}
	s := old.scope
	if !s.trust.anchor.valid() || s.trust.device != s.trust.grant.body.Authority || old.anchors[len(old.anchors)-1] != s.trust.anchor.ref {
		return 0, artifact.ErrAuthority
	}
	before := s.bootstrapPages
	inventory, err := s.readCompleteRosterInventory(ctx, reader, b)
	if err != nil {
		return 0, err
	}
	for id := range old.retiredScaleDevices {
		if inventory.HasDevice(id) {
			return 0, ErrCandidateMembershipTransition
		}
	}
	authority := s.roles[s.trust.device]
	if authority == nil || authority.person.Leaf == nil || !inventory.HasDevice(s.trust.device) || !inventory.HasLeaf(*authority.person.Leaf) {
		return 0, artifact.ErrAuthority
	}
	s.membership = candidateRosterMembershipFromInventory(inventory)
	return s.bootstrapPages - before, nil
}
