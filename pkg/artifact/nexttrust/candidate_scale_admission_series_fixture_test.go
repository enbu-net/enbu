package nexttrust

import (
	"context"
	"crypto/sha512"

	agefile "filippo.io/age"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
	"github.com/enbu-net/enbu/pkg/secretmem"
	"github.com/enbu-net/enbu/pkg/signing"
)

type CandidateScaleStepForTest struct {
	Approval           CandidateReaderApproval
	Slot               uint64
	Person             nextwire.PersonID
	Commits            []CandidateFixtureLocator
	Identity           *agefile.HybridIdentity
	Material           *nextwire.VersionID
	ContinuingMaterial *CandidateScaleMaterialReaderForTest
}
type CandidateScaleMaterialReaderForTest struct {
	Device   nextwire.DeviceID
	Identity *agefile.HybridIdentity
	Version  nextwire.VersionID
}
type CandidateScaleStepObservationForTest struct {
	ContinuingMaterial                                                                             *CandidateFixtureMaterialObservation
	ContinuingMaterialReads, ContinuingMaterialManifests                                           int
	Material                                                                                       *CandidateFixtureMaterialObservation
	MaterialReads, MaterialManifests                                                               int
	Generation                                                                                     uint64
	AuthorReads, AuthorManifests, VerifyReads, VerifyManifests, RecipientReads, RecipientManifests int
	ControlObjects, Live, History                                                                  int
}
type CandidateScaleSeriesObservationForTest struct {
	InitialReads, InitialManifests int
	Steps                          []CandidateScaleStepObservationForTest
}
type CandidateScalePublicationForTest func(*CandidateScaleAdmissionPlanForTest) (*CandidateDeltaFixtureReader, error)

// The fixture retains only actually independently verified in-memory
// monotonic authority state. It never treats a supplied persistent owner
// map as authenticated and does not claim restart/production semantics.
func CandidateRunActualScaleSeriesForTest(ctx context.Context, base *CandidateFixtureOCIReader, delta *CandidateDeltaFixtureReader, in *CandidateScaleAdmissionForTestInput, steps []CandidateScaleStepForTest, signer signing.Signer, publish CandidateScalePublicationForTest, b CandidateFirstCutBudget) (*CandidateScaleSeriesObservationForTest, error) {
	if len(steps) == 0 || len(steps) > CandidateBoundedHistoryLimit || publish == nil {
		return nil, artifact.ErrInvalid
	}
	return secretmem.Run(func() (*CandidateScaleSeriesObservationForTest, error) {
		r, err := base.candidateOperation()
		if err != nil {
			return nil, err
		}
		c := &candidateCountingReader{reader: r}
		old, err := candidateOpenScaleGenesisForTest(ctx, c, in, b.Fixture)
		if err != nil {
			return nil, err
		}
		defer func() { old.scope.close() }()
		out := &CandidateScaleSeriesObservationForTest{InitialReads: c.reads, InitialManifests: candidateSeriesManifestReads(r)}
		verified := map[nextwire.RecordRef]*AnchorProof{old.scope.trust.anchor.ref: old.scope.trust.anchor}
		for i := range steps {
			step := &steps[i]
			next, newDelta, obs, err := candidateActualScaleStepForTest(ctx, old, delta, in, step, verified, signer, publish, b)
			if err != nil {
				return nil, err
			}
			old.scope.close()
			old = next
			delta = newDelta
			out.Steps = append(out.Steps, *obs)
		}
		return out, nil
	})
}
func candidateActualScaleStepForTest(ctx context.Context, old *candidateMembershipContext, delta *CandidateDeltaFixtureReader, in *CandidateScaleAdmissionForTestInput, step *CandidateScaleStepForTest, verified map[nextwire.RecordRef]*AnchorProof, signer signing.Signer, publish CandidateScalePublicationForTest, b CandidateFirstCutBudget) (*candidateMembershipContext, *CandidateDeltaFixtureReader, *CandidateScaleStepObservationForTest, error) {
	ar, err := delta.candidateSeriesOperation(verified)
	if err != nil {
		return nil, nil, nil, err
	}
	ac := &candidateCountingReader{reader: ar}
	intent := &candidateScaleAdmissionIntent{approval: step.Approval, slot: step.Slot, person: step.Person, commits: step.Commits}
	plan, err := candidateAuthorScaleAdmission(ctx, ac, old, &in.Initial, intent, signer, b)
	if err != nil {
		return nil, nil, nil, err
	}
	pub := &CandidateScaleAdmissionPlanForTest{Cut: plan.Cut, Bundles: plan.Bundles, Participant: plan.Participant, Approval: plan.Approval, Generation: plan.Generation, AuthorReads: ac.reads, TreeReads: plan.TreeReads, TreeIntroduced: plan.TreeIntroduced, RosterChanged: plan.RosterChanged, SeatChanged: plan.SeatChanged}
	newDelta, err := publish(pub)
	if err != nil {
		return nil, nil, nil, err
	}
	obs := &CandidateScaleStepObservationForTest{Generation: plan.Generation, AuthorReads: ac.reads, AuthorManifests: candidateSeriesManifestReads(ar), ControlObjects: len(plan.Bundles[0].Objects)}
	next, err := candidateVerifyScaleSeriesStepForTest(ctx, old, newDelta, in, step, verified, intent, plan, obs, b.Fixture)
	if err != nil {
		return nil, nil, nil, err
	}
	return next, newDelta, obs, nil
}
func candidateVerifyScaleSeriesStepForTest(ctx context.Context, old *candidateMembershipContext, delta *CandidateDeltaFixtureReader, in *CandidateScaleAdmissionForTestInput, step *CandidateScaleStepForTest, verified map[nextwire.RecordRef]*AnchorProof, intent *candidateScaleAdmissionIntent, plan *candidateScaleAdmissionPlan, obs *CandidateScaleStepObservationForTest, b CandidateFixtureBudget) (*candidateMembershipContext, error) {
	vr, err := delta.candidateSeriesOperation(verified)
	if err != nil {
		return nil, err
	}
	seen := &candidateScaleAuditReader{reader: vr, control: plan.Cut.Anchor, seen: make(map[nextwire.ObjectID]bool)}
	vc := &candidateCountingReader{reader: seen}
	next, err := candidateCheckScaleAdmission(ctx, vc, old, &in.Initial, intent, &plan.Cut, b)
	if err != nil {
		return nil, err
	}
	keep := false
	defer func() {
		if !keep {
			next.scope.close()
		}
	}()
	for _, raw := range plan.Bundles[0].Objects {
		if !seen.seen[nextwire.ObjectID(sha512.Sum384(raw))] {
			return nil, ErrReference
		}
	}
	obs.VerifyReads, obs.VerifyManifests = vc.reads, candidateSeriesManifestReads(vr)
	obs.Live, obs.History = len(next.snapshot.candidates), len(next.history)
	// Only now may later retained roots resolve through this exact checked
	// Anchor. Recipient verification is independent of authority state.
	verified[next.scope.trust.anchor.ref] = next.scope.trust.anchor
	obs.RecipientReads, obs.RecipientManifests, err = candidateCheckScaleRecipientForTest(ctx, delta, verified, old, next, &plan.Cut, step.Approval.ExpectedDevice, step.Identity, b)
	if err != nil {
		return nil, err
	}
	if step.Material != nil {
		obs.Material, obs.MaterialReads, obs.MaterialManifests, err = candidateCheckScaleMaterialRecipientForTest(ctx, delta, verified, old, next, &plan.Cut, &CandidateScaleMaterialReaderForTest{Device: step.Approval.ExpectedDevice, Identity: step.Identity, Version: *step.Material}, b)
		if err != nil {
			return nil, err
		}
	}
	if step.ContinuingMaterial != nil {
		obs.ContinuingMaterial, obs.ContinuingMaterialReads, obs.ContinuingMaterialManifests, err = candidateCheckScaleMaterialRecipientForTest(ctx, delta, verified, old, next, &plan.Cut, step.ContinuingMaterial, b)
		if err != nil {
			return nil, err
		}
	}
	keep = true
	return next, nil
}

func candidateCheckScaleMaterialRecipientForTest(ctx context.Context, delta *CandidateDeltaFixtureReader, verified map[nextwire.RecordRef]*AnchorProof, old, next *candidateMembershipContext, loc *CandidateFixtureCut, request *CandidateScaleMaterialReaderForTest, b CandidateFixtureBudget) (*CandidateFixtureMaterialObservation, int, int, error) {
	r, err := delta.candidateSeriesOperation(verified)
	if err != nil {
		return nil, 0, 0, err
	}
	c := &candidateCountingReader{reader: r}
	rt := candidateTransitionTrust(old.scope.trust, next.scope.trust.anchor, &loc.Anchor, request.Device)
	s, err := candidateOpenTransitionScope(ctx, c, rt, request.Identity, b)
	if err != nil {
		return nil, 0, 0, err
	}
	defer s.close()
	snap, err := candidateSnapshot(ctx, c, s, rt.anchor, &loc.Snapshot, b)
	if err != nil {
		return nil, 0, 0, err
	}
	v := candidateFindVersion(snap.candidates, request.Version)
	remaining := b.Material
	got, err := candidateTransitionMaterial(ctx, c, v, rt.anchor, &loc.Snapshot, &remaining)
	if err != nil {
		return nil, 0, 0, err
	}
	return got, c.reads, candidateSeriesManifestReads(r), nil
}
