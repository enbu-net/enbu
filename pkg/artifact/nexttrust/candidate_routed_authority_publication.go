package nexttrust

import (
	"context"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/signing"
)

// CandidateRoutedCheckpointPreparation identifies the precise accepted
// prior local pin and authority for a combined actual readback and local
// preparation. The signer is acquired by the shell only after actual
// readback succeeds; it is not a transport or authorization proof.
type CandidateRoutedCheckpointPreparation struct {
	Current       *CandidatePinState
	Expected      uint64
	OutboxDigest  CandidateLocalDigest
	AcquireSigner func(context.Context) (signing.Signer, error)
}
type CandidateRoutedPublication struct {
	Receipt    *CandidatePinReceipt
	Authority  *CandidateScaleAuthorityReceipt
	Checkpoint *CandidateRoutedAuthorityCheckpoint
}

// VerifyAndPrepareCandidateRoutedScaleDeviceAdmission runs a single
// actual operation. Manifest indexes verified by that exact readback
// are reused for preparation only; every other required permanent or
// current manifest is still fetched. No cache survives the operation,
// and no provider or local pin/outbox write occurs here.
func VerifyAndPrepareCandidateRoutedScaleDeviceAdmission(ctx context.Context, base *CandidateDeltaFixtureReader, initial *CandidateFixtureInput, prior *CandidateScaleAuthorityReceipt, input *CandidateScaleDeviceAdmissionInput, cut *CandidateFixtureCut, b CandidateFixtureBudget, request *CandidateRoutedCheckpointPreparation) (*CandidateRoutedPublication, error) {
	if !input.valid() {
		return nil, artifact.ErrInvalid
	}
	return verifyAndPrepareCandidateRoutedAdmission(ctx, base, initial, prior, input.intent(), cut, b, request)
}
func VerifyAndPrepareCandidateRoutedScaleAdmission(ctx context.Context, base *CandidateDeltaFixtureReader, initial *CandidateFixtureInput, prior *CandidateScaleAuthorityReceipt, input *CandidateScaleAdmissionInput, cut *CandidateFixtureCut, b CandidateFixtureBudget, request *CandidateRoutedCheckpointPreparation) (*CandidateRoutedPublication, error) {
	if input == nil {
		return nil, artifact.ErrInvalid
	}
	return verifyAndPrepareCandidateRoutedAdmission(ctx, base, initial, prior, input.intent(), cut, b, request)
}
func verifyAndPrepareCandidateRoutedAdmission(ctx context.Context, base *CandidateDeltaFixtureReader, initial *CandidateFixtureInput, prior *CandidateScaleAuthorityReceipt, input *candidateScaleAdmissionIntent, cut *CandidateFixtureCut, b CandidateFixtureBudget, request *CandidateRoutedCheckpointPreparation) (*CandidateRoutedPublication, error) {
	if initial == nil || cut == nil || !prior.valid() || request == nil || !request.Current.valid() || request.Current.Value != prior.proof.value || request.Current.LocalGeneration != request.Expected || request.AcquireSigner == nil {
		return nil, artifact.ErrInvalid
	}
	if err := prior.CheckPathMode(initial.PathMode); err != nil {
		return nil, err
	}
	if initial.PathMode != CandidateFixtureDirectPath {
		return nil, ErrHandoverUnsupported
	}

	// Keep the exact prior/input snapshot through the actual readback and
	// subsequent preparation. A caller cannot redirect the verified result
	// by mutating its request after the operation begins.
	current := *request.Current
	req := *request
	req.Current = &current
	in := *initial
	expectedCut := *cut
	checked, err := verifyCandidatePublishedScaleAdmissionChecked(ctx, base, &in, prior, input, &expectedCut, b, true)
	if err != nil {
		return nil, err
	}
	return prepareCandidateRoutedPublishedCheckpoint(ctx, base, &in, checked, &req)
}
func prepareCandidateRoutedPublishedCheckpoint(ctx context.Context, base *CandidateDeltaFixtureReader, initial *CandidateFixtureInput, checked *candidateScalePublishedResult, req *CandidateRoutedCheckpointPreparation) (*CandidateRoutedPublication, error) {
	next, changed, err := ApplyCandidatePin(req.Current, checked.pin, req.Expected)
	if err != nil {
		return nil, err
	}
	if !changed || checked.session == nil {
		return nil, artifact.ErrInvalid
	}
	signer, err := req.AcquireSigner(ctx)
	if err != nil {
		return nil, err
	}
	if signer == nil {
		return nil, artifact.ErrAuthority
	}
	defer func() { _ = signer.Close() }()
	access := &CandidatePinnedCheckpointAccess{Genesis: initial.Genesis, Root: initial.Root, Grant: initial.Grant, Device: initial.Device, Identity: initial.Identity}
	checkpoint, err := prepareCandidateRoutedAuthorityCheckpoint(ctx, next, checked.pin, checked.authority, base, access, checked.cardWire, signer, checked.session, req.OutboxDigest)
	if err != nil {
		return nil, err
	}
	return &CandidateRoutedPublication{Receipt: checked.pin, Authority: checked.authority, Checkpoint: checkpoint}, nil
}

// IsScaleAdmission identifies only the two exact candidate admission
// outbox kinds supported by the encrypted authority store. It does not
// confer verification or authorization; callers still need an opaque
// verified intent and an independently checked publication receipt.
func (p *CandidateIssuance) IsScaleAdmission() bool {
	return p != nil && p.reader != nil && ((p.body.Kind == candidateScaleIssuanceKind && p.body.Version == 3) || (p.body.Kind == candidateScaleDeviceIssuanceKind && p.body.Version == 4))
}
