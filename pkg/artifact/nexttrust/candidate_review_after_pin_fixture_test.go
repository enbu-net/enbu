//go:build fixture

package nexttrust_test

import (
	"errors"
	"testing"

	"github.com/enbu-net/enbu/pkg/artifact/nextfixtureoci"
	"github.com/enbu-net/enbu/pkg/artifact/nextpinlocal"
	"github.com/enbu-net/enbu/pkg/artifact/nexttrust"
)

func TestCandidateReviewedPendingAfterActualPin(t *testing.T) {
	t.Parallel()
	checkCandidateRuntimeReviewedDevice(t, true)
}
func simulateReviewedAfterPin(t *testing.T, x *actualScaleOutboxFixture, second *actualScaleSecondOutboxFixture, store *nextpinlocal.Store, delta *nexttrust.CandidateDeltaFixtureReader, initial *nexttrust.CandidateFixtureInput, prior *nexttrust.CandidateScaleAuthorityReceipt, input *nexttrust.CandidateScaleDeviceAdmissionInput, pending *nexttrust.CandidateIssuance, priorRoutes int) {
	t.Helper()
	ctx := t.Context()
	retained, err := nexttrust.DeriveCandidateScaleDevicePendingRoutes(ctx, delta, prior, input, pending, 8192)
	if err != nil {
		t.Fatal(err)
	}
	verified, err := nexttrust.VerifyRecoveredCandidateScaleDeviceAdmissionIssuance(ctx, delta, initial, prior, input, pending, retained, x.f.budget.Fixture)
	if err != nil {
		t.Fatal(err)
	}
	plan, err := verified.Plan()
	if err != nil {
		t.Fatal(err)
	}
	result, err := x.pub.Publish(ctx, []nexttrust.CandidateFixtureBundle{plan.Bundles[1], plan.Bundles[2], plan.Bundles[0]}, []nexttrust.CandidateFixtureLocator{plan.Cut.Snapshot, plan.Cut.Coverage, plan.Cut.Anchor}, second.budget)
	if err != nil {
		t.Fatal(err)
	}
	bindings := append(append([]nexttrust.CandidateOCIRootBinding{}, second.base...), result.Bindings...)
	reader, err := nextfixtureoci.NewLocalReader(x.host, testControlRepo, testDataRepo, bindings, second.budget.Roots)
	if err != nil {
		t.Fatal(err)
	}
	routes := append(append([]nexttrust.CandidateDeltaControlBinding{}, second.routes...), nexttrust.CandidateDeltaControlBinding{Full: plan.Cut.Anchor, Owned: plan.Cut.Anchor, Retained: retained})
	newDelta, err := nexttrust.NewCandidateDeltaFixtureReader(reader, routes, priorRoutes+len(retained))
	if err != nil {
		t.Fatal(err)
	}
	pin, _, err := nexttrust.VerifyCandidatePublishedScaleDeviceAdmission(ctx, newDelta, initial, prior, input, &plan.Cut, x.f.budget.Fixture)
	if err != nil {
		t.Fatal(err)
	}
	fault := errors.New("fixture interrupted after real pin CAS")
	if state, err := store.CompleteIssuanceAfterPinForTest(ctx, pin, 2, func() error { return fault }); state != nil || !errors.Is(err, fault) {
		t.Fatal(state, err)
	}
	if state, err := store.Read(ctx); err != nil || state.Value.Sequence != 2 || state.LocalGeneration != 3 {
		t.Fatal(state, err)
	}
	if _, err := store.ReadIssuance(ctx); err != nil {
		t.Fatal("pending lost before cleanup", err)
	}
}
