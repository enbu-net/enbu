package nexttrust

import (
	"context"
	"crypto/sha512"
	"fmt"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
	"github.com/enbu-net/enbu/pkg/secretmem"
	"github.com/enbu-net/enbu/pkg/signing"
)

type CandidateScaleRemovalRequestForTest struct {
	CompleteRekey                   bool
	NextAdmission, RetiredAdmission *CandidateScaleStepForTest
	Device                          nextwire.DeviceID
	Approval                        nextwire.ApprovalID
	RemovedMaterial                 CandidateScaleMaterialReaderForTest
	ContinuingMaterial              CandidateScaleMaterialReaderForTest
}
type CandidateScaleRemovalObservationForTest struct {
	Rekey                                                                                                 *CandidateScaleRekeyObservationForTest
	Generation                                                                                            uint64
	Pending                                                                                               int
	AuthorReads, AuthorManifests, VerifyReads, VerifyManifests, TreeReads, TreeIntroduced, ControlObjects int
	RemovedPrevious, ContinuingCurrent                                                                    *CandidateFixtureMaterialObservation
	RemovedTreeDenied                                                                                     bool
}

func CandidateRemoveAfterActualScaleForTest(ctx context.Context, base *CandidateFixtureOCIReader, delta *CandidateDeltaFixtureReader, in *CandidateScaleAdmissionForTestInput, steps []CandidateScaleStepForTest, cuts []CandidateFixtureCut, request *CandidateScaleRemovalRequestForTest, signer signing.Signer, publish CandidateScalePublicationForTest, b CandidateFirstCutBudget) (*CandidateScaleRemovalObservationForTest, error) {
	if len(steps) != len(cuts) || request == nil || request.Device != request.RemovedMaterial.Device || len(cuts) >= CandidateBoundedHistoryLimit || request.CompleteRekey && len(cuts)+2 > CandidateBoundedHistoryLimit || request.NextAdmission != nil && (!request.CompleteRekey || len(cuts)+3 > CandidateBoundedHistoryLimit) {
		return nil, artifact.ErrInvalid
	}
	return secretmem.Run(func() (*CandidateScaleRemovalObservationForTest, error) {
		r, err := base.candidateOperation()
		if err != nil {
			return nil, err
		}
		old, err := candidateOpenScaleGenesisForTest(ctx, r, in, b.Fixture)
		if err != nil {
			return nil, err
		}
		defer func() { old.scope.close() }()
		verified := map[nextwire.RecordRef]*AnchorProof{old.scope.trust.anchor.ref: old.scope.trust.anchor}
		for i := range steps {
			st := &steps[i]
			intent := &candidateScaleAdmissionIntent{approval: st.Approval, slot: st.Slot, person: st.Person, commits: st.Commits}
			next, _, _, err := candidateReplayScaleStepWithEvidence(ctx, delta, old, in, intent, &cuts[i], verified, nil, b.Fixture)
			if err != nil {
				return nil, err
			}
			old.scope.close()
			old = next
		}
		return candidateActualScaleRemovalForTest(ctx, delta, old, in, request, verified, signer, publish, b)
	})
}
func candidateActualScaleRemovalForTest(ctx context.Context, delta *CandidateDeltaFixtureReader, old *candidateMembershipContext, in *CandidateScaleAdmissionForTestInput, request *CandidateScaleRemovalRequestForTest, verified map[nextwire.RecordRef]*AnchorProof, signer signing.Signer, publish CandidateScalePublicationForTest, b CandidateFirstCutBudget) (*CandidateScaleRemovalObservationForTest, error) {
	intent := &candidateScaleRemovalIntent{device: request.Device, approval: request.Approval}
	ar, err := delta.candidateSeriesOperation(verified)
	if err != nil {
		return nil, err
	}
	ac := &candidateCountingReader{reader: ar}
	plan, err := candidateAuthorScaleRemoval(ctx, ac, old, intent, signer, b)
	if err != nil {
		return nil, fmt.Errorf("author removal: %w", err)
	}
	p := &CandidateScaleAdmissionPlanForTest{Cut: plan.Cut, Bundles: plan.Bundles, Participant: request.Device, Approval: request.Approval, Generation: plan.Generation, AuthorReads: ac.reads, TreeReads: plan.TreeReads, TreeIntroduced: plan.TreeIntroduced, RosterChanged: plan.RosterChanged, SeatChanged: plan.SeatChanged}
	delta, err = publish(p)
	if err != nil {
		return nil, fmt.Errorf("publish removal: %w", err)
	}
	vr, err := delta.candidateSeriesOperation(verified)
	if err != nil {
		return nil, err
	}
	seen := &candidateScaleAuditReader{reader: vr, control: plan.Cut.Anchor, seen: make(map[nextwire.ObjectID]bool)}
	vc := &candidateCountingReader{reader: seen}
	checked, err := candidateCheckScaleRemoval(ctx, vc, old, &in.Initial, intent, &plan.Cut, b.Fixture)
	if err != nil {
		return nil, fmt.Errorf("verify removal: %w", err)
	}
	next := checked.context
	defer next.scope.close()
	for _, raw := range plan.Bundles[0].Objects {
		if !seen.seen[nextwire.ObjectID(sha512.Sum384(raw))] {
			return nil, ErrReference
		}
	}
	obs := &CandidateScaleRemovalObservationForTest{Generation: plan.Generation, Pending: len(next.rekey.remaining), AuthorReads: ac.reads, AuthorManifests: candidateSeriesManifestReads(ar), VerifyReads: vc.reads, VerifyManifests: candidateSeriesManifestReads(vr), TreeReads: plan.TreeReads, TreeIntroduced: len(checked.changedTree), ControlObjects: len(plan.Bundles[0].Objects)}
	verified[next.scope.trust.anchor.ref] = next.scope.trust.anchor
	if err = candidateCheckRemovedScaleMaterialForTest(ctx, delta, verified, old, next, request, &plan.Cut, checked.changedTree, obs, b.Fixture); err != nil {
		return nil, err
	}
	if request.CompleteRekey {
		obs.Rekey, err = candidateActualScaleRekeyForTest(ctx, delta, next, in, request, verified, signer, publish, b)
		if err != nil {
			return nil, fmt.Errorf("follow-up rekey: %w", err)
		}
	}
	return obs, nil
}
func candidateCheckRemovedScaleMaterialForTest(ctx context.Context, delta *CandidateDeltaFixtureReader, verified map[nextwire.RecordRef]*AnchorProof, old, next *candidateMembershipContext, request *CandidateScaleRemovalRequestForTest, loc *CandidateFixtureCut, treeIDs []nextwire.ObjectID, obs *CandidateScaleRemovalObservationForTest, b CandidateFixtureBudget) error {
	r, err := delta.candidateSeriesOperation(verified)
	if err != nil {
		return err
	}
	previous := old.scope.trust.anchor
	rt := candidateTransitionTrust(old.scope.trust, previous, &old.scope.trust.anchorRoot, request.Device)
	removed, err := candidateOpenTransitionScope(ctx, r, rt, request.RemovedMaterial.Identity, b)
	if err != nil {
		return err
	}
	defer removed.close()
	snap, err := candidateSnapshot(ctx, r, removed, rt.anchor, &old.snapshotRoot, b)
	if err != nil {
		return err
	}
	v := candidateFindVersion(snap.candidates, request.RemovedMaterial.Version)
	remaining := b.Material
	obs.RemovedPrevious, err = candidateTransitionMaterial(ctx, r, v, rt.anchor, &old.snapshotRoot, &remaining)
	if err != nil {
		return err
	}
	found, err := candidateFindLeaf(ctx, r, removed.trust, removed.root, request.Device, b)
	if err != nil {
		return err
	}
	tree := &candidateTreePathPlan{}
	for _, id := range treeIDs {
		raw, err := r.Get(ctx, &loc.Anchor, id, b.MaxPackBytes)
		if err != nil {
			return err
		}
		tree.introduced = append(tree.introduced, raw)
	}
	recipient := &CandidateTreeEditRecipientForTest{Device: request.Device, Identity: request.RemovedMaterial.Identity}
	if err = candidateCheckRemovedTreePathForTest(ctx, r, removed, next.scope.trust, next.scope.root, tree, found, recipient, b); err != nil {
		return err
	}
	obs.RemovedTreeDenied = true
	obs.ContinuingCurrent, _, _, err = candidateCheckScaleMaterialRecipientForTest(ctx, delta, verified, old, next, loc, &request.ContinuingMaterial, b)
	return err
}
