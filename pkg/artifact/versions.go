package artifact

import (
	"slices"

	"github.com/enbu-net/enbu/pkg/artifact/internal/causal"
)

// Versions returns accepted versions of one Artifact, successors before the
// versions they observed. Concurrent ties are deterministic, not temporal.
// Retention may remove material, not accepted causal receipts. If the
// register violates that invariant, never infer a history direction.
func (r *Register) Versions(id ID) ([]Version, error) {
	parents := make(map[Version][]Version)
	for v := range r.known {
		if v.Artifact == id {
			parents[v] = r.observed[v]
		}
	}
	order, ok := causal.Order(parents, CompareVersions)
	if !ok || len(order) != len(parents) {
		return nil, ErrDependency
	}
	slices.Reverse(order)
	return order, nil
}
