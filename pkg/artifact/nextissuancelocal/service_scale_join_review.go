package nextissuancelocal

import (
	"context"
	"errors"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/nextpinlocal"
	"github.com/enbu-net/enbu/pkg/artifact/nexttrust"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
	"github.com/enbu-net/enbu/pkg/signing"
)

// ReviewJoin is called by the internal experimental runtime resolver,
// not a public UI locator form. The returned observation is not a grant.
func (s *ScaleStatusSession) ReviewJoin(ctx context.Context, loc *nexttrust.CandidateFixtureLocator) (*nexttrust.CandidateJoinReviewObservation, error) {
	return s.reviewJoin(ctx, loc, false)
}

// ReviewPendingJoin can re-observe the original prior during exact
// pending cleanup after pin advancement; it does not claim newest state.
func (s *ScaleStatusSession) ReviewPendingJoin(ctx context.Context, loc *nexttrust.CandidateFixtureLocator) (*nexttrust.CandidateJoinReviewObservation, error) {
	return s.reviewJoin(ctx, loc, true)
}
func (s *ScaleStatusSession) reviewedLocalPin(ctx context.Context, access *ScaleWorkspaceAccess, pending bool) (*nexttrust.CandidatePinState, error) {
	if !pending {
		return s.requireCurrentPin(access, ctx)
	}
	want, err := access.Prior.Value()
	if err != nil {
		return nil, err
	}
	staged, err := s.service.store.ReadIssuance(ctx)
	if err != nil {
		return nil, err
	}
	prior, next := staged.Positions()
	local, err := s.service.store.Read(ctx)
	if err != nil {
		return nil, err
	}
	if prior != want || local.Value != prior && local.Value != next {
		return nil, nexttrust.ErrCandidatePinLink
	}
	return local, nil
}
func (s *ScaleStatusSession) reviewJoin(ctx context.Context, loc *nexttrust.CandidateFixtureLocator, pending bool) (*nexttrust.CandidateJoinReviewObservation, error) {
	access, delta, err := s.scaleOperation(ctx)
	if err != nil {
		return nil, err
	}
	before, err := s.reviewedLocalPin(ctx, access, pending)
	if err != nil {
		return nil, err
	}
	review, err := nexttrust.ReviewCandidateScaleJoin(ctx, delta, access.Initial, access.Prior, loc, s.budget)
	if err != nil {
		return nil, err
	}
	after, err := s.reviewedLocalPin(ctx, access, pending)
	if err != nil {
		return nil, err
	}
	if *after != *before {
		return nil, nexttrust.ErrCandidatePinGeneration
	}
	return review, nil
}

// ReviewedScaleDeviceIntent is an explicit local runtime intent assembled
// only after a human comparison. The opaque handle is re-observed after
// restart; no plaintext name/key or serialized proof is trusted from disk.
type ReviewedScaleDeviceIntent struct {
	Review        *nexttrust.CandidateJoinReview
	Selection     *nexttrust.CandidateExistingDeviceSelection
	ComparedNonce artifact.ID
	DisplayName   string
	Commits       []nexttrust.CandidateFixtureLocator
}

func (s *ScaleStatusSession) reviewedIntent(ctx context.Context, in *ReviewedScaleDeviceIntent, pending bool) (*nexttrust.CandidateScaleDeviceAdmissionInput, error) {
	if s == nil || in == nil || in.Selection == nil {
		return nil, artifact.ErrInvalid
	}
	var selected *nexttrust.CandidateExistingDeviceSelection
	var err error
	if !pending {
		selected, err = s.SelectExistingDevice(ctx, in.Selection.Device)
	} else {
		selected, err = s.selectPendingExistingDevice(ctx, in.Selection.Device)
	}

	if err != nil {
		return nil, err
	}
	if *selected != *in.Selection {
		return nil, nexttrust.ErrCandidateIssuanceConflict
	}
	return nexttrust.BuildCandidateReviewedDeviceAdmission(s.access.Prior, in.Review, selected, in.ComparedNonce, in.DisplayName, in.Commits)
}
func (s *ScaleStatusSession) selectPendingExistingDevice(ctx context.Context, device nextwire.DeviceID) (*nexttrust.CandidateExistingDeviceSelection, error) {
	access, delta, err := s.scaleOperation(ctx)
	if err != nil {
		return nil, err
	}
	before, err := s.reviewedLocalPin(ctx, access, true)
	if err != nil {
		return nil, err
	}
	selected, err := nexttrust.SelectCandidateExistingDevice(ctx, delta, access.Initial, access.Prior, device, s.budget)
	if err != nil {
		return nil, err
	}
	after, err := s.reviewedLocalPin(ctx, access, true)
	if err != nil {
		return nil, err
	}
	if *after != *before {
		return nil, nexttrust.ErrCandidatePinGeneration
	}
	return selected, nil
}

func (s *ScaleStatusSession) PrepareReviewedDeviceAdmission(ctx context.Context, in *ReviewedScaleDeviceIntent, signer signing.Signer, b nexttrust.CandidateFirstCutBudget, maxRetained, pendingLimit int) (*PreparedScaleDeviceAdmission, error) {
	intent, err := s.reviewedIntent(ctx, in, false)
	if err != nil {
		return nil, err
	}
	return s.PrepareDeviceAdmission(ctx, intent, signer, b, maxRetained, pendingLimit)
}
func (s *ScaleStatusSession) ResumeReviewedDeviceAdmission(ctx context.Context, in *ReviewedScaleDeviceIntent, maxRetained int, expected uint64) (*ScaleDeviceRuntimeCompletion, error) {
	intent, err := s.reviewedIntent(ctx, in, true)
	if err != nil {
		return nil, err
	}
	return s.ResumeDeviceAdmission(ctx, intent, maxRetained, expected)
}

// ScaleReviewPosition identifies the checked prior and actual local pin
// generation for a short-lived application review. It is not a receipt.
type ScaleReviewPosition struct {
	Prior, Current, PendingNext nexttrust.CandidatePinValue
	LocalGeneration             uint64
	Pending                     bool
}

func (s *ScaleStatusSession) ReviewPosition(ctx context.Context, pending bool) (ScaleReviewPosition, error) {
	if s == nil || s.service == nil || s.access.Prior == nil {
		return ScaleReviewPosition{}, artifact.ErrInvalid
	}
	prior, err := s.access.Prior.Value()
	if err != nil {
		return ScaleReviewPosition{}, err
	}
	local, err := s.reviewedLocalPin(ctx, &s.access, pending)
	if err != nil {
		return ScaleReviewPosition{}, err
	}
	pos := ScaleReviewPosition{Prior: prior, Current: local.Value, LocalGeneration: local.LocalGeneration, Pending: pending}
	staged, err := s.service.store.ReadIssuance(ctx)
	if !pending {
		if err == nil {
			return ScaleReviewPosition{}, nexttrust.ErrCandidateIssuanceConflict
		}
		if !errors.Is(err, nextpinlocal.ErrNoCandidateIssuance) {
			return ScaleReviewPosition{}, err
		}
		return pos, nil
	}
	if err != nil {
		return ScaleReviewPosition{}, err
	}
	old, next := staged.Positions()
	if old != prior || local.Value != old && local.Value != next {
		return ScaleReviewPosition{}, nexttrust.ErrCandidatePinLink
	}
	pos.PendingNext = next

	return pos, nil
}

func (s *ScaleStatusSession) SelectPendingExistingDevice(ctx context.Context, device nextwire.DeviceID) (*nexttrust.CandidateExistingDeviceSelection, error) {
	return s.selectPendingExistingDevice(ctx, device)
}

type ScaleRosterChoicesObservation struct {
	Page     *nexttrust.CandidateRosterChoicePage
	Position ScaleReviewPosition
}

// RosterChoices exposes a bounded authority-only display page. Selection
// and approval still independently verify the actual selected seat/card.
func (s *ScaleStatusSession) RosterChoices(ctx context.Context, page int, pending bool) (*ScaleRosterChoicesObservation, error) {
	before, err := s.ReviewPosition(ctx, pending)
	if err != nil {
		return nil, err
	}
	access, delta, err := s.scaleOperation(ctx)
	if err != nil {
		return nil, err
	}
	choices, err := nexttrust.ReadCandidateScaleRosterChoices(ctx, delta, access.Initial, access.Prior, page, s.budget)
	if err != nil {
		return nil, err
	}
	after, err := s.ReviewPosition(ctx, pending)
	if err != nil {
		return nil, err
	}
	if before != after {
		return nil, nexttrust.ErrCandidatePinGeneration
	}
	return &ScaleRosterChoicesObservation{Page: choices, Position: after}, nil
}
