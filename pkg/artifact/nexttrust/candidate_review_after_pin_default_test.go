//go:build !fixture

package nexttrust_test

import (
	"testing"

	"github.com/enbu-net/enbu/pkg/artifact/nextpinlocal"
	"github.com/enbu-net/enbu/pkg/artifact/nexttrust"
)

// Only the fixture-tag suite injects the internal exact after-pin failure.
func simulateReviewedAfterPin(t *testing.T, _ *actualScaleOutboxFixture, _ *actualScaleSecondOutboxFixture, _ *nextpinlocal.Store, _ *nexttrust.CandidateDeltaFixtureReader, _ *nexttrust.CandidateFixtureInput, _ *nexttrust.CandidateScaleAuthorityReceipt, _ *nexttrust.CandidateScaleDeviceAdmissionInput, _ *nexttrust.CandidateIssuance, _ int) {
	t.Helper()
	t.Fatal("after-pin fixture build required")
}
