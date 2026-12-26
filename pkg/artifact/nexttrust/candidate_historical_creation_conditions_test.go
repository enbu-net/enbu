package nexttrust

import (
	"context"
	"testing"

	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
)

type HistoricalCreationDispositionForTest uint8

const (
	HistoricalCreationUnknownRetryForTest HistoricalCreationDispositionForTest = iota
	HistoricalCreationPendingCurrentForTest
	HistoricalCreationAlreadySettledForTest
	HistoricalCreationAuthorReviewForTest
	HistoricalCreationWriterForbiddenForTest
	HistoricalCreationConditionalKnownPinForTest
)

type HistoricalCreationConditionsForTest struct {
	Disposition HistoricalCreationDispositionForTest
	Source      *HistoricalLateSourceObservationForTest
	Material    *HistoricalSourceMaterialObservationForTest
}

func historicalCreationEarlyDispositionForTest(state HistoricalLateCoverageStateForTest) (HistoricalCreationDispositionForTest, bool) {
	switch state {
	case HistoricalLateCoveredForTest, HistoricalLateHandledForTest:
		return HistoricalCreationAlreadySettledForTest, true
	case HistoricalLatePendingCurrentForTest:
		return HistoricalCreationPendingCurrentForTest, true
	default:
		return HistoricalCreationUnknownRetryForTest, false
	}
}

// ObserveHistoricalDirectCreationConditionsForTest composes actual
// source, retained coverage, known-chain writer and full material
// observations in separate exact read-only operations. It covers only
// direct fresh creations with no observed/base dependency; there is no
// permission to import, approve, write, prune or advance a pin. Even
// ConditionalKnownPin is not a newest-provider discovery proof.
func ObserveHistoricalDirectCreationConditionsForTest(ctx context.Context, source *CandidateDeltaFixtureReader, w *HistoricalControlWitnessForTest, initial *CandidateFixtureInput, current *CandidateScaleAuthorityReceipt, sourceAnchor nextwire.RecordRef, commit CandidateFixtureLocator, coverage []CandidateFixtureLocator, b CandidateFixtureBudget, maxPlain uint64) (*HistoricalCreationConditionsForTest, error) {
	out := &HistoricalCreationConditionsForTest{}
	signed, signer, err := observeHistoricalLateSourceWithSignerForTest(ctx, source, w, initial, current, sourceAnchor, commit, coverage, b)
	out.Source = signed
	if signed == nil || !signed.SourceAuthenticated {
		return out, err
	}
	if disposition, done := historicalCreationEarlyDispositionForTest(signed.Coverage); done {
		out.Disposition = disposition
		return out, err
	}
	if err != nil {
		return out, err
	}
	if signed.Coverage != HistoricalLateUnlistedKnownWindowForTest && signed.Coverage != HistoricalLateUnknownForTest {
		return out, ErrReference
	}
	if signed.WriterState != HistoricalWriterContinuousKnownChainForTest {
		// Distinguish an actual current authenticated nonwriter from a
		// currently active writer who needs review of historical breaks.
		// Missing role evidence stays Unknown, not a removal assertion.
		role, e := ObserveHistoricalControlRoleForTest(ctx, source, w, initial, current, current.proof.value.Anchor, signer, b)
		if e != nil {
			return out, e
		}
		out.Disposition = historicalCreationWriterDispositionForTest(signed.WriterState, role)
		return out, nil
	}
	if signed.Coverage == HistoricalLateUnknownForTest {
		// Complete current signed horizon comparison, but older source
		// status is unknown. This is review, never a new application.
		out.Disposition = HistoricalCreationAuthorReviewForTest
		return out, nil
	}
	material, err := ObserveHistoricalSourceMaterialForTest(ctx, source, w, initial, current, sourceAnchor, commit, b, maxPlain)
	if err != nil {
		return out, err
	}
	out.Material = material
	for _, e := range material.Edits {
		if e.Material == nil || e.ObservedCount != 0 || e.MergeBasePresent || e.CurrentCandidatePresent || (e.Creation != HistoricalCreationAnchorInWindowForTest && e.Creation != HistoricalCreationSuccessorAtHorizonForTest) {
			out.Disposition = HistoricalCreationAuthorReviewForTest
			return out, nil
		}
	}
	out.Disposition = HistoricalCreationConditionalKnownPinForTest
	return out, nil
}
func TestHistoricalCreationSettledNoOpRules(t *testing.T) {
	t.Parallel()
	for _, state := range []HistoricalLateCoverageStateForTest{HistoricalLateCoveredForTest, HistoricalLateHandledForTest} {
		if d, ok := historicalCreationEarlyDispositionForTest(state); !ok || d != HistoricalCreationAlreadySettledForTest {
			t.Fatal(state, d)
		}
	}
	if _, ok := historicalCreationEarlyDispositionForTest(HistoricalLateUnknownForTest); ok {
		t.Fatal("unknown settled")
	}
	if _, ok := historicalCreationEarlyDispositionForTest(HistoricalLateUnlistedKnownWindowForTest); ok {
		t.Fatal("unlisted alone settled")
	}
}

func historicalCreationWriterDispositionForTest(state HistoricalWriterStateForTest, role *HistoricalControlRoleForTest) HistoricalCreationDispositionForTest {
	if role == nil {
		return HistoricalCreationUnknownRetryForTest
	}
	if !role.Writer {
		return HistoricalCreationWriterForbiddenForTest
	}
	if state == HistoricalWriterRightAbsentForTest || state == HistoricalWriterReviewForTest {
		return HistoricalCreationAuthorReviewForTest
	}
	return HistoricalCreationUnknownRetryForTest
}
func TestHistoricalCreationWriterReviewDisposition(t *testing.T) {
	t.Parallel()
	if d := historicalCreationWriterDispositionForTest(HistoricalWriterRightAbsentForTest, nil); d != HistoricalCreationUnknownRetryForTest {
		t.Fatal(d)
	}
	if d := historicalCreationWriterDispositionForTest(HistoricalWriterRightAbsentForTest, &HistoricalControlRoleForTest{Writer: false}); d != HistoricalCreationWriterForbiddenForTest {
		t.Fatal(d)
	}
	for _, state := range []HistoricalWriterStateForTest{HistoricalWriterRightAbsentForTest, HistoricalWriterReviewForTest} {
		if d := historicalCreationWriterDispositionForTest(state, &HistoricalControlRoleForTest{Writer: true}); d != HistoricalCreationAuthorReviewForTest {
			t.Fatal(d)
		}
	}
	if d := historicalCreationWriterDispositionForTest(HistoricalWriterUnknownForTest, &HistoricalControlRoleForTest{Writer: true}); d != HistoricalCreationUnknownRetryForTest {
		t.Fatal(d)
	}
}
