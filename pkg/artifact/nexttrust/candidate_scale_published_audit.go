package nexttrust

import (
	"context"
	"sync"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
)

// On actual published verification, each newly owned object's exact
// descriptor must be checked from its own real root, not routed to a
// prior root by a supplied retained binding. Every introduced object
// must have been consumed by independent protocol verification.
type candidateScalePublishedAuditReader struct {
	seenMu sync.Mutex
	base   *candidateDeltaSession
	cut    CandidateFixtureCut
	seen   map[CandidateFixtureLocator]map[nextwire.ObjectID]bool
}

func (r *candidateScalePublishedAuditReader) Get(ctx context.Context, loc *CandidateFixtureLocator, id nextwire.ObjectID, budget int) ([]byte, error) {
	if loc == nil {
		return nil, artifact.ErrInvalid
	}
	raw, err := r.base.Get(ctx, loc, id, budget)
	if err == nil && (*loc == r.cut.Anchor || *loc == r.cut.Snapshot || *loc == r.cut.Coverage) {
		r.seenMu.Lock()
		defer r.seenMu.Unlock()
		if r.seen[*loc] == nil {
			r.seen[*loc] = make(map[nextwire.ObjectID]bool)
		}
		r.seen[*loc][id] = true
	}
	return raw, err
}
func (r *candidateScalePublishedAuditReader) complete() error {
	source, ok := r.base.reader.(*candidateOCIReadSession)
	if !ok {
		return artifact.ErrInvalid
	}
	binding, ok := r.base.byFull[r.cut.Anchor]
	if !ok || binding.Owned != r.cut.Anchor {
		return ErrReference
	}
	locs := [3]CandidateFixtureLocator{r.cut.Anchor, r.cut.Snapshot, r.cut.Coverage}
	for i := range locs {
		loc := locs[i]
		descriptors, ok := source.manifests[loc]
		if !ok || len(descriptors) == 0 {
			return ErrCandidateIssuanceInventory
		}
		for id := range descriptors {
			if !r.seen[loc][id] {
				return ErrCandidateIssuanceInventory
			}
			if loc == r.cut.Anchor {
				if _, ok := binding.Retained[id]; ok {
					return ErrReference
				}
			}
		}
	}
	return nil
}

func (r *candidateScalePublishedAuditReader) candidateCanBatch() bool {
	return r != nil && r.base != nil && r.base.candidateCanBatch()
}
func (r *candidateScalePublishedAuditReader) candidateBatch(ctx context.Context, loc *CandidateFixtureLocator, ids []nextwire.ObjectID, maxBytes int) ([][]byte, error) {
	if !r.candidateCanBatch() {
		return nil, ErrHandoverUnsupported
	}
	return candidateParallelObjects(ctx, r, loc, ids, maxBytes)
}
