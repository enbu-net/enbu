package nexttrust

import (
	"context"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
)

// CandidateDeltaControlBinding is an explicit fixture-only owner hint.
// Full is the logical input's former flat locator; Owned is the actual
// new root containing only this Anchor's introduced control objects.
// A retained object lookup is allowed only through an already verified
// same-term ancestor's actual owned root. The hint does not establish
// authorization or a durable authenticated locator index.
type CandidateDeltaControlBinding struct {
	Full, Owned CandidateFixtureLocator
	Retained    map[nextwire.ObjectID]CandidateFixtureLocator
}
type CandidateDeltaFixtureReader struct {
	source *CandidateFixtureOCIReader
	byFull map[CandidateFixtureLocator]CandidateDeltaControlBinding
}
type candidateDeltaSession struct {
	reader   candidateObjectReader
	byFull   map[CandidateFixtureLocator]CandidateDeltaControlBinding
	verified map[nextwire.RecordRef]*AnchorProof
}

// NewCandidateDeltaFixtureReader deliberately accepts no ambient cache.
// Owner hints are bounded and explicit; actual selected bytes must pass
// the existing exact OCI descriptor and signed protocol checks.
func NewCandidateDeltaFixtureReader(source *CandidateFixtureOCIReader, bindings []CandidateDeltaControlBinding, maxRoutes int) (*CandidateDeltaFixtureReader, error) {
	if source == nil || maxRoutes < 0 || len(bindings) > source.budget.MaxRoots {
		return nil, artifact.ErrInvalid
	}
	out := &CandidateDeltaFixtureReader{source: source, byFull: make(map[CandidateFixtureLocator]CandidateDeltaControlBinding, len(bindings))}
	owned := make(map[CandidateFixtureLocator]int, len(bindings))
	for i := range bindings {
		b := &bindings[i]
		if err := candidateOwner(&b.Full, b.Full.Owner, CandidateFixtureAnchorControl); err != nil {
			return nil, err
		}
		if err := candidateOwner(&b.Owned, b.Full.Owner, CandidateFixtureAnchorControl); err != nil {
			return nil, err
		}
		if b.Full.Root != b.Owned.Root || b.Full.Root != fixtureRootAddress(b.Full.Role, b.Full.Owner) || len(b.Retained) > maxRoutes {
			return nil, ErrReference
		}
		if _, ok := source.bindings[b.Owned]; !ok {
			return nil, ErrReference
		}
		if _, ok := out.byFull[b.Full]; ok {
			return nil, ErrReference
		}
		if _, ok := owned[b.Owned]; ok {
			return nil, ErrReference
		}
		maxRoutes -= len(b.Retained)
		copyBinding := CandidateDeltaControlBinding{Full: b.Full, Owned: b.Owned, Retained: make(map[nextwire.ObjectID]CandidateFixtureLocator, len(b.Retained))}
		for id := range b.Retained {
			owner := b.Retained[id]
			// The current Anchor's record must be read from its own root,
			// and a retained owner must have been declared earlier.
			if _, ok := owned[owner]; !ok || id == b.Full.Owner.Object {
				return nil, ErrReference
			}
			copyBinding.Retained[id] = owner
		}
		out.byFull[b.Full] = copyBinding
		owned[b.Owned] = i
	}
	return out, nil
}

func (r *CandidateDeltaFixtureReader) candidateOperation() (candidateObjectReader, error) {
	return r.candidateSeriesOperation(nil)
}
func (r *CandidateDeltaFixtureReader) candidateSeriesOperation(verified map[nextwire.RecordRef]*AnchorProof) (candidateObjectReader, error) {
	if r == nil || r.source == nil || r.byFull == nil {
		return nil, artifact.ErrInvalid
	}
	base, err := r.source.candidateOperation()
	if err != nil {
		return nil, err
	}
	return &candidateDeltaSession{reader: base, byFull: r.byFull, verified: verified}, nil
}
func (s *candidateDeltaSession) Get(ctx context.Context, loc *CandidateFixtureLocator, id nextwire.ObjectID, maxBytes int) ([]byte, error) {
	if loc == nil {
		return nil, artifact.ErrInvalid
	}
	b, ok := s.byFull[*loc]
	if !ok {
		return s.reader.Get(ctx, loc, id, maxBytes)
	}
	if owner, ok := b.Retained[id]; ok {
		prior := s.verified[owner.Owner]
		if !prior.valid() || prior.ref != owner.Owner {
			return nil, ErrReference
		}
		if requested := s.verified[loc.Owner]; requested != nil &&
			(!sameTerm(prior, requested) || prior.body.Seq >= requested.body.Seq) {
			return nil, ErrReference
		}
		// Only series replay supplies ancestors, after exact consecutive
		// Anchor verification. No global lookup or fallback on failure.
		return s.reader.Get(ctx, &owner, id, maxBytes)
	}
	return s.reader.Get(ctx, &b.Owned, id, maxBytes)
}

// The verified ancestry and retained-route maps are immutable during
// one explicit batch; the underlying OCI session synchronizes its cache.
func (s *candidateDeltaSession) candidateCanBatch() bool {
	b, ok := s.reader.(candidateBatchObjectReader)
	return ok && b.candidateCanBatch()
}
func (s *candidateDeltaSession) candidateBatch(ctx context.Context, loc *CandidateFixtureLocator, ids []nextwire.ObjectID, maxBytes int) ([][]byte, error) {
	if !s.candidateCanBatch() {
		return nil, ErrHandoverUnsupported
	}
	return candidateParallelObjects(ctx, s, loc, ids, maxBytes)
}
