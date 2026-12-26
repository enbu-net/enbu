package nexttrust

import (
	"context"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
	"github.com/enbu-net/enbu/pkg/secretmem"
)

// CandidateJoinReview is an in-memory opaque observation bound to the
// actual prior signed authority and exact signed Join. It is not an
// approval, durable receipt, user comparison, or permission oracle.
type CandidateJoinReview struct {
	prior  CandidatePinValue
	loc    CandidateFixtureLocator
	device nextwire.DeviceID
	nonce  artifact.ID
}

// Only necessary local admin display fields leave the observation. The
// plaintext display label is not kept in the opaque review.
type CandidateJoinReviewObservation struct {
	Handle          *CandidateJoinReview
	Device          nextwire.DeviceID
	ComparisonNonce artifact.ID
	DisplayName     string
}

// ReviewCandidateScaleJoin observes a specific internally resolved Join
// locator without granting rights. No tag/list discovery or remote write.
func ReviewCandidateScaleJoin(ctx context.Context, base *CandidateDeltaFixtureReader, initial *CandidateFixtureInput, prior *CandidateScaleAuthorityReceipt, loc *CandidateFixtureLocator, b CandidateFixtureBudget) (*CandidateJoinReviewObservation, error) {
	if base == nil || initial == nil || !prior.valid() || loc == nil {
		return nil, artifact.ErrInvalid
	}
	return secretmem.Run(func() (*CandidateJoinReviewObservation, error) {
		reader, err := base.openScaleOperation(prior.proof, nil)
		if err != nil {
			return nil, err
		}
		old, err := candidateReopenScaleAuthorityReceipt(ctx, reader, initial, prior.proof, b)
		if err != nil {
			return nil, err
		}
		defer old.scope.close()
		join, _, err := candidateReadAuthorityJoin(ctx, reader, old.scope.trust, loc, b)
		if err != nil {
			return nil, err
		}
		if old.scope.membership == nil || old.scope.membership.hasDevice(join.Device) || old.retiredScaleDevices[join.Device] {
			return nil, artifact.ErrAuthority
		}
		plain, err := candidateOpenJoinDisplayName(join, initial.Identity)
		if err != nil {
			return nil, err
		}
		defer clear(plain)
		review := &CandidateJoinReview{prior: prior.proof.value, loc: *loc, device: join.Device, nonce: join.Request.Nonce}
		return &CandidateJoinReviewObservation{Handle: review, Device: join.Device, ComparisonNonce: join.Request.Nonce, DisplayName: string(plain)}, nil
	})
}

// Build only after the caller explicitly supplies the compared nonce,
// selected existing device and prior. Authoring/recovery independently
// verifies the actual Join and current person/seat/approval again. The
// label is display-only for same-person admission, not a rename.
func BuildCandidateReviewedDeviceAdmission(prior *CandidateScaleAuthorityReceipt, review *CandidateJoinReview, selection *CandidateExistingDeviceSelection, comparedNonce artifact.ID, displayName string, commits []CandidateFixtureLocator) (*CandidateScaleDeviceAdmissionInput, error) {
	if !prior.valid() || review == nil || selection == nil || !validCandidateJoinName(displayName) {
		return nil, artifact.ErrInvalid
	}
	if review.prior != prior.proof.value || review.device == (nextwire.DeviceID{}) || review.nonce != comparedNonce || review.loc.Role != CandidateFixtureJoinRequest {
		return nil, artifact.ErrAuthority
	}
	approval := &CandidateReaderApproval{Join: review.loc, ExpectedDevice: review.device, ExpectedNonce: comparedNonce, Name: displayName}
	return NewCandidateScaleDeviceAdmissionInput(approval, *selection, commits), nil
}
