package nexttrust

import (
	"context"
	"sync"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
)

// Explicit batch capability. An older audit/counting wrapper cannot
// accidentally inherit concurrent access to its mutable maps.
type candidateBatchObjectReader interface {
	candidateCanBatch() bool
	candidateBatch(ctx context.Context, loc *CandidateFixtureLocator, ids []nextwire.ObjectID, maxBytes int) ([][]byte, error)
}

const candidateMaxPathBatchBytes = 64 << 20

// Bounded only for this isolated candidate's local work; not a new
// normative protocol object limit. The largest depth has at most 31
// interior node refs. Never start a duplicate or unbounded read.
func candidateParallelObjects(ctx context.Context, r candidateObjectReader, loc *CandidateFixtureLocator, ids []nextwire.ObjectID, maxBytes int) ([][]byte, error) {
	if loc == nil || r == nil || maxBytes <= 0 {
		return nil, artifact.ErrInvalid
	}
	if len(ids) > 31 {
		return nil, nextwire.ErrPayloadBudget
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if len(ids) == 0 {
		return [][]byte{}, nil
	}
	if maxBytes > candidateMaxPathBatchBytes/len(ids) {
		return nil, nextwire.ErrPayloadBudget
	}
	seen := make(map[nextwire.ObjectID]bool, len(ids))
	for _, id := range ids {
		if seen[id] {
			return nil, ErrReference
		}
		seen[id] = true
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	out := make([][]byte, len(ids))
	var wg sync.WaitGroup
	var once sync.Once
	var first error
	for i, id := range ids {
		wg.Go(func() {
			wire, err := r.Get(ctx, loc, id, maxBytes)
			if err != nil {
				once.Do(func() { first = err; cancel() })
				return
			}
			out[i] = wire
		})
	}
	wg.Wait()
	if first != nil {
		return nil, first
	}
	return out, nil
}
func (r *CandidateFixtureReader) candidateCanBatch() bool { return r != nil && r.roots != nil }
func (s *candidateOCIReadSession) candidateCanBatch() bool {
	if s == nil || s.source == nil {
		return false
	}
	_, ok := s.source.transport.(interface{ CandidateConcurrentReadSafe() })
	return ok
}
func (r *CandidateFixtureReader) candidateBatch(ctx context.Context, loc *CandidateFixtureLocator, ids []nextwire.ObjectID, maxBytes int) ([][]byte, error) {
	if !r.candidateCanBatch() {
		return nil, ErrHandoverUnsupported
	}
	return candidateParallelObjects(ctx, r, loc, ids, maxBytes)
}
func (s *candidateOCIReadSession) candidateBatch(ctx context.Context, loc *CandidateFixtureLocator, ids []nextwire.ObjectID, maxBytes int) ([][]byte, error) {
	if !s.candidateCanBatch() {
		return nil, ErrHandoverUnsupported
	}
	return candidateParallelObjects(ctx, s, loc, ids, maxBytes)
}
