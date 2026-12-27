package nexttrust

import (
	"context"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
	"github.com/enbu-net/enbu/pkg/secretmem"
)

// Test-only selected retained-object transport experiment. An object ID
// addresses its blob directly, so only the size comes from an untrusted
// sidecar. Exact
// semantic identity and every normal protocol check remain mandatory.
// Introduced roots and data roots use normal strict manifest ownership.
// Bypassed old manifest membership/liveness is not independently
// established here.
type candidateDirectControlFixtureReader struct {
	base   *candidateDeltaSession
	sizes  map[nextwire.ObjectID]int64
	direct int
}

func (r *candidateDirectControlFixtureReader) Get(ctx context.Context, loc *CandidateFixtureLocator, id nextwire.ObjectID, maxBytes int) ([]byte, error) {
	if loc == nil {
		return nil, artifact.ErrInvalid
	}
	binding, ok := r.base.byFull[*loc]
	if !ok {
		return r.base.Get(ctx, loc, id, maxBytes)
	}
	owner, retained := binding.Retained[id]
	if !retained {
		return r.base.Get(ctx, loc, id, maxBytes)
	}
	prior := r.base.verified[owner.Owner]
	if !prior.valid() || prior.ref != owner.Owner {
		return nil, ErrReference
	}
	if requested := r.base.verified[loc.Owner]; requested != nil && (!sameTerm(prior, requested) || prior.body.Seq >= requested.body.Seq) {
		return nil, ErrReference
	}
	size, ok := r.sizes[id]
	if !ok {
		return nil, ErrReference
	}
	source := candidateExactOCISession(r.base)
	if source == nil {
		return nil, artifact.ErrInvalid
	}
	raw, err := source.source.ReadObjectWithoutOwnership(ctx, CandidateFixtureControl, id, size, maxBytes)
	if err != nil {
		return nil, err
	}
	r.direct++
	return raw, nil
}

type CandidateDirectScaleReplayForTest struct {
	InitialReads, InitialManifests, AuthorityReads, AuthorityManifests, DirectRetainedReads, MinManifests, MaxManifests, FirstManifests, LastManifests int
	Final                                                                                                                                              nextwire.RecordRef
	Live, History                                                                                                                                      int
}

func CandidateReplayScaleByObjectIDForTest(ctx context.Context, base *CandidateFixtureOCIReader, delta *CandidateDeltaFixtureReader, in *CandidateScaleAdmissionForTestInput, steps []CandidateScaleStepForTest, cuts []CandidateFixtureCut, sizes map[nextwire.ObjectID]int64, b CandidateFixtureBudget) (*CandidateDirectScaleReplayForTest, error) {
	if len(steps) == 0 || len(steps) != len(cuts) || len(cuts) > CandidateBoundedHistoryLimit || len(sizes) > 8192 {
		return nil, artifact.ErrInvalid
	}
	return secretmem.Run(func() (*CandidateDirectScaleReplayForTest, error) {
		r, err := base.candidateOperation()
		if err != nil {
			return nil, err
		}
		c := &candidateCountingReader{reader: r}
		old, err := candidateOpenScaleGenesisForTest(ctx, c, in, b)
		if err != nil {
			return nil, err
		}
		defer func() { old.scope.close() }()
		out := &CandidateDirectScaleReplayForTest{InitialReads: c.reads, InitialManifests: candidateSeriesManifestReads(r)}
		verified := map[nextwire.RecordRef]*AnchorProof{old.scope.trust.anchor.ref: old.scope.trust.anchor}
		for i := range steps {
			st := &steps[i]
			intent := &candidateScaleAdmissionIntent{approval: st.Approval, slot: st.Slot, person: st.Person, commits: st.Commits}
			next, reads, manifests, direct, err := candidateDirectScaleStepForTest(ctx, delta, old, in, intent, &cuts[i], verified, sizes, b)
			if err != nil {
				return nil, err
			}
			old.scope.close()
			old = next
			out.AuthorityReads += reads
			out.AuthorityManifests += manifests
			out.DirectRetainedReads += direct
			if i == 0 {
				out.FirstManifests = manifests
				out.MinManifests = manifests
			}
			out.MinManifests = min(out.MinManifests, manifests)
			out.MaxManifests = max(out.MaxManifests, manifests)
			out.LastManifests = manifests
		}
		out.Final = old.scope.trust.anchor.ref
		out.Live = len(old.snapshot.candidates)
		out.History = len(old.history)
		return out, nil
	})
}
func candidateDirectScaleStepForTest(ctx context.Context, delta *CandidateDeltaFixtureReader, old *candidateMembershipContext, in *CandidateScaleAdmissionForTestInput, intent *candidateScaleAdmissionIntent, loc *CandidateFixtureCut, verified map[nextwire.RecordRef]*AnchorProof, sizes map[nextwire.ObjectID]int64, b CandidateFixtureBudget) (*candidateMembershipContext, int, int, int, error) {
	r, err := delta.candidateSeriesOperation(verified)
	if err != nil {
		return nil, 0, 0, 0, err
	}
	d, ok := r.(*candidateDeltaSession)
	if !ok {
		return nil, 0, 0, 0, artifact.ErrInvalid
	}
	direct := &candidateDirectControlFixtureReader{base: d, sizes: sizes}
	c := &candidateCountingReader{reader: direct}
	next, err := candidateCheckScaleAdmission(ctx, c, old, &in.Initial, intent, loc, b)
	if err != nil {
		return nil, 0, 0, 0, err
	}
	verified[next.scope.trust.anchor.ref] = next.scope.trust.anchor
	return next, c.reads, candidateSeriesManifestReads(r), direct.direct, nil
}
