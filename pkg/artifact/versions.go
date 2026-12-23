package artifact

import (
	"slices"

	"github.com/enbu-net/enbu/pkg/artifact/internal/causal"
)

// Versions returns accepted versions of one Artifact, successors before the
// versions they observed. Concurrent ties are deterministic, not temporal.
// ApplyVerified and ReplayReceipts both require the full same-Artifact
// parent chain. A cut can retire material, but it restores the register from
// those receipts; access filtering only removes rows after sorting.
// Never infer a history direction from an incomplete accepted graph.
func (r *Register) Versions(id ID) ([]Version, error) {
	parents := make(map[Version][]Version)
	for v, observed := range r.observed {
		if v.Artifact == id {
			parents[v] = observed
		}
	}
	order, ok := causal.Order(parents, CompareVersions)
	if !ok || len(order) != len(parents) {
		return nil, ErrDependency
	}
	slices.Reverse(order)
	return order, nil
}
