package artifact

import "slices"

// Versions returns all accepted version IDs for an Artifact in digest order.
// It includes causal receipts, which may outlive the associated material.
func (r *Register) Versions(id ID) []Version {
	var versions []Version
	for v := range r.known {
		if v.Artifact == id {
			versions = append(versions, v)
		}
	}
	slices.SortFunc(versions, CompareVersions)
	return versions
}
