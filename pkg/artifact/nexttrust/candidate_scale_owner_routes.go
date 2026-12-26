package nexttrust

import (
	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
)

func candidateScaleOwnerMap(r *candidateScaleAuthorityReceipt) map[nextwire.RecordRef]CandidateFixtureLocator {
	out := make(map[nextwire.RecordRef]CandidateFixtureLocator, len(r.owners))
	for i := range r.owners {
		loc := &r.owners[i]
		out[loc.Owner] = *loc
	}
	return out
}

// Each physical prior root locator is the exact one independently
// observed during the actual verified chain, not merely a new manifest
// bearing the same owner statement. The source still verifies actual
// current requested bytes and descriptor/lifetime semantics separately.
// The optional next root is not a prior proof and cannot own retained
// objects through itself or any future/unverified branch.
func candidateValidateScaleRoutes(base *CandidateDeltaFixtureReader, r *candidateScaleAuthorityReceipt, next *CandidateFixtureLocator) error {
	if base == nil || !r.valid() {
		return artifact.ErrInvalid
	}
	return candidateValidatePublicOwnerRoutes(base, candidateScaleOwnerMap(r), r.verified, next)
}

// Reused for a distinct verified public writer witness; callers must
// first independently establish the immutable chain and owner context.
func candidateValidatePublicOwnerRoutes(base *CandidateDeltaFixtureReader, owners map[nextwire.RecordRef]CandidateFixtureLocator, verified map[nextwire.RecordRef]*AnchorProof, next *CandidateFixtureLocator) error {
	want := len(owners)
	if next != nil {
		want++
	}
	if len(base.byFull) != want {
		return ErrReference
	}
	for loc := range base.byFull {
		binding := base.byFull[loc]
		if binding.Full != loc || binding.Owned != loc {
			return ErrReference
		}
		proof := verified[loc.Owner]
		if next == nil || loc != *next {
			if owners[loc.Owner] != loc || !proof.valid() {
				return ErrReference
			}
		}
		for id := range binding.Retained {
			owner := binding.Retained[id]
			prior := verified[owner.Owner]
			if owners[owner.Owner] != owner || !prior.valid() || proof != nil && prior.body.Seq >= proof.body.Seq {
				return ErrReference
			}
		}
	}
	if next != nil {
		if _, ok := base.byFull[*next]; !ok {
			return ErrReference
		}
	}
	return nil
}

// CandidateScaleRetainedRoutes is an explicit local candidate transport
// hint map, not an authority proof or a durable locator index.
type CandidateScaleRetainedRoutes = map[nextwire.ObjectID]CandidateFixtureLocator

// CheckCandidateScaleRouteBudget preflights before cloning user-supplied
// candidate route maps. These bounds are local resource choices.
func CheckCandidateScaleRouteBudget(routes []CandidateDeltaControlBinding, retained CandidateScaleRetainedRoutes, maxRoutes, maxRoots int) error {
	if maxRoutes < 0 || maxRoots < 0 {
		return artifact.ErrInvalid
	}
	if maxRoutes > 1<<20 || len(routes) > maxRoots || len(retained) > 8192 || len(retained) > maxRoutes {
		return nextwire.ErrPayloadBudget
	}
	remaining := maxRoutes - len(retained)
	for i := range routes {
		if len(routes[i].Retained) > remaining {
			return nextwire.ErrPayloadBudget
		}
		remaining -= len(routes[i].Retained)
	}
	return nil
}
