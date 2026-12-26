package nextrepo

import (
	"context"

	"github.com/enbu-net/enbu/pkg/artifact/nexttrust"
	"github.com/enbu-net/enbu/pkg/signing"
)

func PrepareCandidateJoinRequest(ctx context.Context, a *nexttrust.CandidateJoinAuthority, signer signing.Signer, recipient, name string, b nexttrust.CandidateFixtureBudget) (*nexttrust.CandidateJoinPlan, error) {
	return nexttrust.PrepareCandidateJoinRequest(ctx, a, signer, recipient, name, b)
}
func PrepareCandidateReaderAdmission(ctx context.Context, source *nexttrust.CandidateFixtureReader, in *nexttrust.CandidateReaderAdmissionInput, signer signing.Signer, b nexttrust.CandidateFirstCutBudget) (*nexttrust.CandidateReaderAdmissionPlan, error) {
	return nexttrust.PrepareCandidateReaderAdmission(ctx, source, in, signer, b)
}

func PrepareCandidateWriterPromotion(ctx context.Context, source *nexttrust.CandidateFixtureReader, in *nexttrust.CandidateWriterPromotionInput, signer signing.Signer, b nexttrust.CandidateFirstCutBudget) (*nexttrust.CandidateWriterPromotionPlan, error) {
	return nexttrust.PrepareCandidateWriterPromotion(ctx, source, in, signer, b)
}

func PrepareCandidateReaderRemoval(ctx context.Context, source *nexttrust.CandidateFixtureReader, in *nexttrust.CandidateReaderRemovalInput, signer signing.Signer, b nexttrust.CandidateFirstCutBudget) (*nexttrust.CandidateReaderRemovalPlan, error) {
	return nexttrust.PrepareCandidateReaderRemoval(ctx, source, in, signer, b)
}

func PrepareCandidatePostRemovalCreation(ctx context.Context, source *nexttrust.CandidateFixtureReader, in *nexttrust.CandidateAfterRemovalInput, signer signing.Signer, req *nexttrust.CandidateCreationInput, b nexttrust.CandidateCreationBudget) (*nexttrust.CandidateCreationPlan, error) {
	return nexttrust.PrepareCandidatePostRemovalCreation(ctx, source, in, signer, req, b)
}
func PrepareCandidateRemovalRekey(ctx context.Context, source *nexttrust.CandidateFixtureReader, in *nexttrust.CandidateRemovalRekeyInput, signer signing.Signer, b nexttrust.CandidateFirstCutBudget) (*nexttrust.CandidateCutPlan, error) {
	return nexttrust.PrepareCandidateRemovalRekey(ctx, source, in, signer, b)
}

func PrepareCandidateMembershipTransition(ctx context.Context, source *nexttrust.CandidateFixtureReader, initial *nexttrust.CandidateFixtureInput, coverage *nexttrust.CandidateFixtureLocator, prior *nexttrust.CandidatePinReceipt, change *nexttrust.CandidateMembershipChange, signer signing.Signer, b nexttrust.CandidateFirstCutBudget) (*nexttrust.CandidateMembershipAuthorPlan, error) {
	return nexttrust.PrepareCandidateMembershipTransition(ctx, source, initial, coverage, prior, change, signer, b)
}

func PrepareCandidateMembershipCreation(ctx context.Context, source *nexttrust.CandidateFixtureReader, initial *nexttrust.CandidateFixtureInput, coverage *nexttrust.CandidateFixtureLocator, prior *nexttrust.CandidatePinReceipt, signer signing.Signer, req *nexttrust.CandidateCreationInput, b nexttrust.CandidateCreationBudget) (*nexttrust.CandidateCreationPlan, error) {
	return nexttrust.PrepareCandidateMembershipCreation(ctx, source, initial, coverage, prior, signer, req, b)
}

// PrepareCandidateScaleAdmission composes actual verified candidate
// authority reopening and a fresh reader admission plan. This is the
// isolated next-protocol authoring boundary; no current application,
// durable pin, external registry or default protocol selection changes.
func PrepareCandidateScaleAdmission(ctx context.Context, source *nexttrust.CandidateDeltaFixtureReader, initial *nexttrust.CandidateFixtureInput, prior *nexttrust.CandidateScaleAuthorityReceipt, input *nexttrust.CandidateScaleAdmissionInput, signer signing.Signer, b nexttrust.CandidateFirstCutBudget) (*nexttrust.CandidateCutPlan, error) {
	return nexttrust.PrepareCandidateScaleAdmission(ctx, source, initial, prior, input, signer, b)
}

// PrepareCandidateScaleDeviceAdmission is the explicit same-person lane.
func PrepareCandidateScaleDeviceAdmission(ctx context.Context, source *nexttrust.CandidateDeltaFixtureReader, initial *nexttrust.CandidateFixtureInput, prior *nexttrust.CandidateScaleAuthorityReceipt, input *nexttrust.CandidateScaleDeviceAdmissionInput, signer signing.Signer, b nexttrust.CandidateFirstCutBudget) (*nexttrust.CandidateCutPlan, error) {
	return nexttrust.PrepareCandidateScaleDeviceAdmission(ctx, source, initial, prior, input, signer, b)
}

// PrepareCandidateScaleWriterPromotion is a proof-only single-device
// promotion candidate. It does not publish or create a durable receipt.
func PrepareCandidateScaleWriterPromotion(ctx context.Context, source *nexttrust.CandidateDeltaFixtureReader, initial *nexttrust.CandidateFixtureInput, prior *nexttrust.CandidateScaleAuthorityReceipt, input *nexttrust.CandidateScaleWriterPromotionInput, signer signing.Signer, b nexttrust.CandidateFirstCutBudget) (*nexttrust.CandidateCutPlan, error) {
	return nexttrust.PrepareCandidateScaleWriterPromotion(ctx, source, initial, prior, input, signer, b)
}
