package nexttrust

import (
	"bytes"
	"context"
	"encoding/hex"
	"errors"
	"maps"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
	"github.com/enbu-net/enbu/pkg/secretmem"
	ocispec "github.com/opencontainers/image-spec/specs-go/v1"
)

type candidatePermanentManifestEvidence struct {
	manifest    CandidateOCIManifestID
	descriptors map[nextwire.ObjectID]ocispec.Descriptor
}
type candidatePermanentManifestCache struct {
	roots               map[CandidateFixtureLocator]candidatePermanentManifestEvidence
	objects, maxObjects int
}

func newCandidatePermanentManifestCache(maxObjects int) *candidatePermanentManifestCache {
	return &candidatePermanentManifestCache{roots: make(map[CandidateFixtureLocator]candidatePermanentManifestEvidence), maxObjects: maxObjects}
}
func candidateExactOCISession(r candidateObjectReader) *candidateOCIReadSession {
	switch x := r.(type) {
	case *candidateOCIReadSession:
		return x
	case *candidateDeltaSession:
		return candidateExactOCISession(x.reader)
	default:
		return nil
	}
}

// Evidence can only come from an actual exact decoded OCI manifest and
// an older independently verified Anchor, in this same fixture operation.
// It proves previously observed immutable ownership, NOT present manifest
// availability. Every selected blob is still freshly fetched and verified.
func (c *candidatePermanentManifestCache) remember(r candidateObjectReader, verified map[nextwire.RecordRef]*AnchorProof) error {
	s := candidateExactOCISession(r)
	if s == nil {
		return artifact.ErrInvalid
	}
	for loc, d := range s.manifests {
		if loc.Role != CandidateFixtureAnchorControl || !verified[loc.Owner].valid() {
			continue
		}
		manifest, ok := s.source.bindings[loc]
		if !ok {
			return ErrReference
		}
		if prev, ok := c.roots[loc]; ok {
			if prev.manifest != manifest {
				return ErrReference
			}
			continue
		}
		if len(d) > c.maxObjects-c.objects {
			return nextwire.ErrPayloadBudget
		}
		// The decoder-created descriptor map is private and immutable after
		// publication into the session; transport receives only a copy with
		// annotations removed. Do not retain raw packs, keys or plaintext.
		c.roots[loc] = candidatePermanentManifestEvidence{manifest: manifest, descriptors: d}
		c.objects += len(d)
	}
	return nil
}
func (c *candidatePermanentManifestCache) seed(r candidateObjectReader, verified map[nextwire.RecordRef]*AnchorProof) (int, error) {
	s := candidateExactOCISession(r)
	if s == nil {
		return 0, artifact.ErrInvalid
	}
	for loc, e := range c.roots {
		if !verified[loc.Owner].valid() {
			return 0, ErrReference
		}
		actual, ok := s.source.bindings[loc]
		if !ok || actual != e.manifest {
			return 0, ErrReference
		}
		if _, ok = s.manifests[loc]; ok {
			return 0, ErrReference
		}
		s.manifests[loc] = e.descriptors
	}
	return len(s.manifests), nil
}

type CandidateScaleReplayForTest struct {
	receipt                                                   *candidateScaleAuthorityReceipt
	InitialReads, InitialManifests                            int
	AuthorityReads, AuthorityManifests                        int
	FirstManifests, LastManifests, MinManifests, MaxManifests int
	CacheRoots, CacheObjects                                  int
	Final                                                     nextwire.RecordRef
	Live, History                                             int
}

// Replay exactly the same published series. Only the authority's
// already-verified immutable permanent ownership metadata may be
// reused. This is an isolated selected-read comparison, not an
// audit of every older root's continued presence or recipient state.
func CandidateReplayActualScaleForTest(ctx context.Context, base *CandidateFixtureOCIReader, delta *CandidateDeltaFixtureReader, in *CandidateScaleAdmissionForTestInput, steps []CandidateScaleStepForTest, cuts []CandidateFixtureCut, warm bool, b CandidateFixtureBudget) (*CandidateScaleReplayForTest, error) {
	if len(steps) == 0 || len(steps) != len(cuts) || len(cuts) > CandidateBoundedHistoryLimit {
		return nil, artifact.ErrInvalid
	}
	return candidateReplayScaleWithPermanentEvidence(ctx, base, delta, in, steps, cuts, warm, b)
}

func candidateReplayScaleWithPermanentEvidence(ctx context.Context, base *CandidateFixtureOCIReader, delta *CandidateDeltaFixtureReader, in *CandidateScaleAdmissionForTestInput, steps []CandidateScaleStepForTest, cuts []CandidateFixtureCut, warm bool, b CandidateFixtureBudget) (*CandidateScaleReplayForTest, error) {
	return secretmem.Run(func() (*CandidateScaleReplayForTest, error) {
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
		verified := map[nextwire.RecordRef]*AnchorProof{old.scope.trust.anchor.ref: old.scope.trust.anchor}
		var cache *candidatePermanentManifestCache
		if warm {
			cache = newCandidatePermanentManifestCache(8192)
			if err = cache.remember(r, verified); err != nil {
				return nil, err
			}
		}
		out := &CandidateScaleReplayForTest{InitialReads: c.reads, InitialManifests: candidateSeriesManifestReads(r)}
		for i := range steps {
			st := &steps[i]
			intent := &candidateScaleAdmissionIntent{approval: st.Approval, slot: st.Slot, person: st.Person, commits: st.Commits}
			next, objects, manifests, err := candidateReplayScaleStepWithEvidence(ctx, delta, old, in, intent, &cuts[i], verified, cache, b)
			if err != nil {
				return nil, err
			}
			old.scope.close()
			old = next
			out.AuthorityReads += objects
			out.AuthorityManifests += manifests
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
		if cache != nil {
			out.CacheRoots = len(cache.roots)
			out.CacheObjects = cache.objects
		}
		out.receipt, err = candidateMakeScaleAuthorityReceipt(old, verified, &cuts[len(cuts)-1])
		if err != nil {
			return nil, err
		}

		return out, nil
	})
}
func candidateReplayScaleStepWithEvidence(ctx context.Context, delta *CandidateDeltaFixtureReader, old *candidateMembershipContext, in *CandidateScaleAdmissionForTestInput, intent *candidateScaleAdmissionIntent, loc *CandidateFixtureCut, verified map[nextwire.RecordRef]*AnchorProof, cache *candidatePermanentManifestCache, b CandidateFixtureBudget) (*candidateMembershipContext, int, int, error) {
	r, err := delta.candidateSeriesOperation(verified)
	if err != nil {
		return nil, 0, 0, err
	}
	seeded := 0
	if cache != nil {
		seeded, err = cache.seed(r, verified)
		if err != nil {
			return nil, 0, 0, err
		}
	}
	c := &candidateCountingReader{reader: r}
	next, err := candidateCheckScaleAdmission(ctx, c, old, &in.Initial, intent, loc, b)
	if err != nil {
		return nil, 0, 0, err
	}
	verified[next.scope.trust.anchor.ref] = next.scope.trust.anchor
	if cache != nil {
		if err = cache.remember(r, verified); err != nil {
			next.scope.close()
			return nil, 0, 0, err
		}
	}
	return next, c.reads, candidateSeriesManifestReads(r) - seeded, nil
}

// The external callback alters only the verified loopback synthetic
// fixture's selected blob after exact ownership evidence was observed.
func CandidateRejectWarmPermanentBlobForTest(ctx context.Context, base *CandidateFixtureOCIReader, in *CandidateScaleAdmissionForTestInput, alter func(string), b CandidateFixtureBudget) (bool, error) {
	return secretmem.Run(func() (bool, error) {
		r, err := base.candidateOperation()
		if err != nil {
			return false, err
		}
		old, err := candidateOpenScaleGenesisForTest(ctx, r, in, b)
		if err != nil {
			return false, err
		}
		defer old.scope.close()
		a := old.scope.trust.anchor
		verified := map[nextwire.RecordRef]*AnchorProof{a.ref: a}
		cache := newCandidatePermanentManifestCache(8192)
		if err = cache.remember(r, verified); err != nil {
			return false, err
		}
		if err = candidateRejectInvalidWarmManifestBindingForTest(base, cache, verified, in.Initial.Anchor); err != nil {
			return false, err
		}
		desc, ok := cache.roots[in.Initial.Anchor].descriptors[a.body.Keys.Tree]
		if !ok {
			return false, ErrReference
		}
		fresh, err := base.candidateOperation()
		if err != nil {
			return false, err
		}
		seeded, err := cache.seed(fresh, verified)
		if err != nil {
			return false, err
		}
		alter(desc.Digest.String())
		got, err := fresh.Get(ctx, &in.Initial.Anchor, a.body.Keys.Tree, b.MaxPackBytes)
		return got == nil && err != nil && seeded == candidateSeriesManifestReads(fresh), nil
	})
}
func candidateRejectInvalidWarmManifestBindingForTest(base *CandidateFixtureOCIReader, cache *candidatePermanentManifestCache, verified map[nextwire.RecordRef]*AnchorProof, loc CandidateFixtureLocator) error {
	fresh, err := base.candidateOperation()
	if err != nil {
		return err
	}
	if _, err = cache.seed(fresh, nil); !errors.Is(err, ErrReference) {
		return artifact.ErrInvalid
	}
	wrong := *base
	wrong.bindings = maps.Clone(base.bindings)
	id := wrong.bindings[loc]
	id[0] ^= 1
	wrong.bindings[loc] = id
	fresh, err = wrong.candidateOperation()
	if err != nil {
		return err
	}
	if _, err = cache.seed(fresh, verified); !errors.Is(err, ErrReference) {
		return artifact.ErrInvalid
	}
	return nil
}

// A selected immutable blob read is intentionally weaker than a new
// permanent-root existence audit. Demonstrate the distinction explicitly.
func CandidateObserveWarmManifestLossForTest(ctx context.Context, base *CandidateFixtureOCIReader, in *CandidateScaleAdmissionForTestInput, remove func(string), b CandidateFixtureBudget) (bool, error) {
	return secretmem.Run(func() (bool, error) {
		r, err := base.candidateOperation()
		if err != nil {
			return false, err
		}
		old, err := candidateOpenScaleGenesisForTest(ctx, r, in, b)
		if err != nil {
			return false, err
		}
		defer old.scope.close()
		a := old.scope.trust.anchor
		verified := map[nextwire.RecordRef]*AnchorProof{a.ref: a}
		cache := newCandidatePermanentManifestCache(8192)
		if err = cache.remember(r, verified); err != nil {
			return false, err
		}
		original, err := r.Get(ctx, &in.Initial.Anchor, a.body.Keys.Tree, b.MaxPackBytes)
		if err != nil {
			return false, err
		}
		fresh, err := base.candidateOperation()
		if err != nil {
			return false, err
		}
		if _, err = cache.seed(fresh, verified); err != nil {
			return false, err
		}
		id := cache.roots[in.Initial.Anchor].manifest
		remove("sha256:" + hex.EncodeToString(id[:]))
		cached, err := fresh.Get(ctx, &in.Initial.Anchor, a.body.Keys.Tree, b.MaxPackBytes)
		if err != nil || !bytes.Equal(original, cached) {
			return false, err
		}
		cold, err := base.ReadExactObject(ctx, &in.Initial.Anchor, a.body.Keys.Tree, b.MaxPackBytes)
		return cold == nil && err != nil, nil
	})
}

type CandidateScaleReceiptReopenForTest struct {
	Reads, Manifests, CompleteRosterPages, Live, History int
	Final                                                nextwire.RecordRef
}

func CandidateReopenScaleReplayForTest(ctx context.Context, delta *CandidateDeltaFixtureReader, in *CandidateScaleAdmissionForTestInput, old *CandidateScaleReplayForTest, expectedDevice nextwire.DeviceID, b CandidateFixtureBudget) (*CandidateScaleReceiptReopenForTest, error) {
	if old == nil || !old.receipt.valid() {
		return nil, artifact.ErrInvalid
	}
	return secretmem.Run(func() (*CandidateScaleReceiptReopenForTest, error) {
		r, err := delta.candidateSeriesOperation(maps.Clone(old.receipt.verified))
		if err != nil {
			return nil, err
		}
		c := &candidateCountingReader{reader: r}
		current, err := candidateReopenScaleAuthorityReceipt(ctx, c, &in.Initial, old.receipt, b)
		if err != nil {
			return nil, err
		}
		defer current.scope.close()
		if current.scope.membership == nil || !current.scope.membership.hasDevice(expectedDevice) {
			return nil, artifact.ErrAuthority
		}
		return &CandidateScaleReceiptReopenForTest{Reads: c.reads, Manifests: candidateSeriesManifestReads(r), CompleteRosterPages: current.scope.bootstrapPages, Live: len(current.snapshot.candidates), History: len(current.history), Final: current.scope.trust.anchor.ref}, nil
	})
}
