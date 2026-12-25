package nexttrust

import (
	"context"
	"crypto/sha512"
	"errors"
	"slices"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
	"github.com/enbu-net/enbu/pkg/signing"
)

type CandidateScaleRekeyObservationForTest struct {
	FreshAdmission                                                                        *CandidateScaleStepObservationForTest
	RefreshedRosterPages                                                                  int
	RetiredAdmissionDenied, RemovedDeniedAfterFresh                                       bool
	Generation, Sequence                                                                  uint64
	Remaining, AuthorReads, AuthorManifests, VerifyReads, VerifyManifests, ControlObjects int
	Current                                                                               *CandidateFixtureMaterialObservation
	OldChunkIDsAbsent                                                                     bool
	RemovedDenied                                                                         bool
}

func candidateActualScaleRekeyForTest(ctx context.Context, delta *CandidateDeltaFixtureReader, old *candidateMembershipContext, in *CandidateScaleAdmissionForTestInput, request *CandidateScaleRemovalRequestForTest, verified map[nextwire.RecordRef]*AnchorProof, signer signing.Signer, publish CandidateScalePublicationForTest, b CandidateFirstCutBudget) (*CandidateScaleRekeyObservationForTest, error) {
	change := &CandidateMembershipChange{Mode: CandidateMembershipMaterialRekey, RekeyVersions: []nextwire.VersionID{request.ContinuingMaterial.Version}}
	ar, err := delta.candidateSeriesOperation(verified)
	if err != nil {
		return nil, err
	}
	ac := &candidateCountingReader{reader: ar}
	plan, err := candidateAuthorScaleRekey(ctx, ac, old, change, signer, b)
	if err != nil {
		return nil, err
	}
	if len(plan.Bundles[0].Objects) != 1 {
		return nil, ErrReference
	}
	before := candidateFindVersion(old.snapshot.candidates, request.ContinuingMaterial.Version)
	if before == nil || before.Value == nil || before.Value.Material.Blob == nil {
		return nil, ErrCandidateMaterialUnavailable
	}
	for _, raw := range plan.Bundles[1].Objects {
		if slices.Contains(before.Value.Material.Blob.Chunks, nextwire.ObjectID(sha512.Sum384(raw))) {
			return nil, ErrCandidateMembershipTransition
		}
	}
	pub := &CandidateScaleAdmissionPlanForTest{Cut: plan.Cut, Bundles: plan.Bundles, Generation: old.scope.trust.anchor.body.Keys.Generation, AuthorReads: ac.reads}
	delta, err = publish(pub)
	if err != nil {
		return nil, err
	}
	vr, err := delta.candidateSeriesOperation(verified)
	if err != nil {
		return nil, err
	}
	vc := &candidateCountingReader{reader: vr}
	next, err := candidateCheckScaleRekey(ctx, vc, old, &in.Initial, change, &plan.Cut, b.Fixture)
	if err != nil {
		return nil, err
	}
	defer next.scope.close()
	obs := &CandidateScaleRekeyObservationForTest{Generation: next.scope.trust.anchor.body.Keys.Generation, Sequence: next.scope.trust.anchor.body.Seq, Remaining: len(next.rekey.remaining), AuthorReads: ac.reads, AuthorManifests: candidateSeriesManifestReads(ar), VerifyReads: vc.reads, VerifyManifests: candidateSeriesManifestReads(vr), ControlObjects: len(plan.Bundles[0].Objects), OldChunkIDsAbsent: true}
	verified[next.scope.trust.anchor.ref] = next.scope.trust.anchor
	if err = candidateCheckScaleRekeyRecipientsForTest(ctx, delta, verified, old, next, request, &plan.Cut, obs, b.Fixture); err != nil {
		return nil, err
	}
	rr, err := delta.candidateSeriesOperation(verified)
	if err != nil {
		return nil, err
	}
	if duplicate, err := candidateAuthorScaleRekey(ctx, rr, next, change, signer, b); duplicate != nil || !errors.Is(err, ErrHandoverUnsupported) {
		return nil, ErrCandidateMembershipTransition
	}
	if request.NextAdmission != nil {
		if err = candidateRefreshAndAdmitForTest(ctx, delta, next, in, request, verified, signer, publish, obs, b); err != nil {
			return nil, err
		}
	}
	return obs, nil
}
func candidateCheckScaleRekeyRecipientsForTest(ctx context.Context, delta *CandidateDeltaFixtureReader, verified map[nextwire.RecordRef]*AnchorProof, old, next *candidateMembershipContext, request *CandidateScaleRemovalRequestForTest, loc *CandidateFixtureCut, obs *CandidateScaleRekeyObservationForTest, b CandidateFixtureBudget) error {
	r, err := delta.candidateSeriesOperation(verified)
	if err != nil {
		return err
	}
	rt := candidateTransitionTrust(old.scope.trust, next.scope.trust.anchor, &loc.Anchor, request.Device)
	denied, err := candidateOpenTransitionScope(ctx, r, rt, request.RemovedMaterial.Identity, b)
	if denied != nil {
		denied.close()
		return ErrCandidateRemovedLeafRetained
	}
	if !errors.Is(err, artifact.ErrAuthority) {
		if err != nil {
			return err
		}
		return ErrCandidateRemovedLeafRetained
	}
	obs.RemovedDenied = true
	obs.Current, _, _, err = candidateCheckScaleMaterialRecipientForTest(ctx, delta, verified, old, next, loc, &request.ContinuingMaterial, b)
	return err
}

func candidateRefreshAndAdmitForTest(ctx context.Context, delta *CandidateDeltaFixtureReader, old *candidateMembershipContext, in *CandidateScaleAdmissionForTestInput, request *CandidateScaleRemovalRequestForTest, verified map[nextwire.RecordRef]*AnchorProof, signer signing.Signer, publish CandidateScalePublicationForTest, obs *CandidateScaleRekeyObservationForTest, b CandidateFirstCutBudget) error {
	if request.RetiredAdmission == nil || request.RetiredAdmission.Approval.ExpectedDevice != request.Device {
		return artifact.ErrInvalid
	}
	r, err := delta.candidateSeriesOperation(verified)
	if err != nil {
		return err
	}
	obs.RefreshedRosterPages, err = candidateRefreshScaleInventory(ctx, r, old, b.Fixture)
	if err != nil {
		return err
	}
	stale := &candidateScaleAdmissionIntent{approval: request.RetiredAdmission.Approval, slot: request.NextAdmission.Slot, person: request.NextAdmission.Person}
	if plan, err := candidateAuthorScaleAdmission(ctx, r, old, &in.Initial, stale, signer, b); plan != nil || !errors.Is(err, ErrHandoverUnsupported) {
		return ErrCandidateMembershipTransition
	}
	obs.RetiredAdmissionDenied = true
	next, newDelta, admitted, err := candidateActualScaleStepForTest(ctx, old, delta, in, request.NextAdmission, verified, signer, publish, b)
	if err != nil {
		return err
	}
	defer next.scope.close()
	obs.FreshAdmission = admitted
	rr, err := newDelta.candidateSeriesOperation(verified)
	if err != nil {
		return err
	}
	rt := candidateTransitionTrust(old.scope.trust, next.scope.trust.anchor, &next.scope.trust.anchorRoot, request.Device)
	denied, err := candidateOpenTransitionScope(ctx, rr, rt, request.RemovedMaterial.Identity, b.Fixture)
	if denied != nil {
		denied.close()
		return ErrCandidateRemovedLeafRetained
	}
	if !errors.Is(err, artifact.ErrAuthority) {
		if err != nil {
			return err
		}
		return ErrCandidateRemovedLeafRetained
	}
	obs.RemovedDeniedAfterFresh = true
	return nil
}
