package nextissuancelocal

import (
	"context"
	"errors"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/nextpinlocal"
	"github.com/enbu-net/enbu/pkg/artifact/nexttrust"
)

// Recovery phase is only a local, checked observation. No phase authorizes
// retry or certifies a remote publication result.
type ScaleApprovalRecoveryPhase uint8

const (
	ScaleApprovalReady ScaleApprovalRecoveryPhase = iota + 1
	ScaleApprovalPendingReview
	ScaleApprovalPendingCleanupReview
)

type ScaleApprovalRecoveryStatus struct {
	Phase           ScaleApprovalRecoveryPhase
	LocalGeneration uint64
}

// ApprovalRecovery checks exact prior authority, local pin, and any staged
// signed v4 header. On pending, explicit original Join review and actual
// full recovery/readback are still required. Missing, corrupt, foreign or
// unreadable evidence returns an error, never a successful pending claim.
func (s *ScaleStatusSession) ApprovalRecovery(ctx context.Context) (*ScaleApprovalRecoveryStatus, error) {
	if s == nil || s.service == nil || s.access.Prior == nil {
		return nil, artifact.ErrInvalid
	}
	local, err := s.service.store.Read(ctx)
	if err != nil {
		return nil, err
	}
	prior, err := s.access.Prior.Value()
	if err != nil {
		return nil, err
	}
	pending, err := s.service.store.ReadIssuance(ctx)
	if errors.Is(err, nextpinlocal.ErrNoCandidateIssuance) {
		return s.approvalReady(ctx, local, &prior)
	}
	if err != nil {
		return nil, err
	}
	stagedPrior, stagedNext := pending.Positions()
	if stagedPrior != prior || local.Value != prior && local.Value != stagedNext {
		return nil, nexttrust.ErrCandidatePinLink
	}
	access, delta, err := s.scaleOperation(ctx)
	if err != nil {
		return nil, err
	}
	if err = nexttrust.CheckCandidateScaleDevicePendingHeader(ctx, delta, access.Initial, access.Prior, pending, s.budget); err != nil {
		return nil, err
	}
	exact, err := s.service.store.ReadIssuance(ctx)
	if err != nil {
		return nil, err
	}
	after, err := s.service.store.Read(ctx)
	if err != nil {
		return nil, err
	}
	if *after != *local || !pending.SamePendingWire(exact) {
		return nil, nexttrust.ErrCandidateIssuanceConflict
	}
	phase := ScaleApprovalPendingReview
	if local.Value == stagedNext {
		phase = ScaleApprovalPendingCleanupReview
	}
	return &ScaleApprovalRecoveryStatus{Phase: phase, LocalGeneration: local.LocalGeneration}, nil
}
func (s *ScaleStatusSession) approvalReady(ctx context.Context, local *nexttrust.CandidatePinState, prior *nexttrust.CandidatePinValue) (*ScaleApprovalRecoveryStatus, error) {
	if local.Value != *prior {
		return nil, nexttrust.ErrCandidatePinLink
	}
	status, err := s.Status(ctx)
	if err != nil {
		return nil, err
	}
	if status.LocalGeneration != local.LocalGeneration || status.Verified.Pin != local.Value {
		return nil, nexttrust.ErrCandidatePinGeneration
	}
	if _, err = s.service.store.ReadIssuance(ctx); !errors.Is(err, nextpinlocal.ErrNoCandidateIssuance) {
		if err == nil {
			return nil, nexttrust.ErrCandidateIssuanceConflict
		}
		return nil, err
	}
	after, err := s.service.store.Read(ctx)
	if err != nil {
		return nil, err
	}
	if *after != *local {
		return nil, nexttrust.ErrCandidatePinGeneration
	}
	return &ScaleApprovalRecoveryStatus{Phase: ScaleApprovalReady, LocalGeneration: local.LocalGeneration}, nil
}
