package nexttrust

import (
	"context"
	"crypto/sha512"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
)

type candidateDeviceSelection [sha512.Size384]byte
type candidateDeviceIssuanceBody struct {
	_         struct{} `cbor:",toarray"`
	Body      candidateIssuanceBody
	Selection candidateDeviceSelection
}
type candidateDeviceSelectionBody struct {
	_                struct{} `cbor:",toarray"`
	Domain           string
	Prior            CandidatePinValue
	Person           nextwire.PersonID
	Slot             uint64
	ExistingDevice   nextwire.DeviceID
	ExistingApproval nextwire.ApprovalID
	Join             CandidateFixtureLocator
	NewDevice        nextwire.DeviceID
	Nonce            artifact.ID
	Commits          []CandidateFixtureLocator
}

// Display name is not an authorization field for a same-person device
// admission: the independently verified prior person's name is unchanged.
// Never store the display name or raw selection in pending bytes.
func candidateDeviceSelectionDigest(in *candidateScaleAdmissionIntent, prior *CandidatePinValue) (candidateDeviceSelection, error) {
	if in == nil || !prior.valid() {
		return candidateDeviceSelection{}, artifact.ErrInvalid
	}
	if in.existing == nil {
		return candidateDeviceSelection{}, nil
	}
	if in.existing.device == (nextwire.DeviceID{}) || in.existing.approval == (nextwire.ApprovalID{}) || len(in.commits) > 1 {
		return candidateDeviceSelection{}, artifact.ErrInvalid
	}
	body := candidateDeviceSelectionBody{Domain: "enbu.next.same-person.selection.v1", Prior: *prior, Person: in.person, Slot: in.slot, ExistingDevice: in.existing.device, ExistingApproval: in.existing.approval, Join: in.approval.Join, NewDevice: in.approval.ExpectedDevice, Nonce: in.approval.ExpectedNonce, Commits: append([]CandidateFixtureLocator{}, in.commits...)}
	raw, err := artifact.EncodeBounded(&body, 4096)
	if err != nil {
		return candidateDeviceSelection{}, err
	}
	defer clear(raw)
	return sha512.Sum384(raw), nil
}
func candidateCheckPendingSelection(in *candidateScaleAdmissionIntent, prior *CandidatePinValue, pending *CandidateIssuance) error {
	sel, err := candidateDeviceSelectionDigest(in, prior)
	if err != nil {
		return err
	}
	if in.existing == nil {
		if pending.body.Kind != candidateScaleIssuanceKind || pending.body.Version != 3 || pending.selection != (candidateDeviceSelection{}) {
			return ErrCandidateIssuanceConflict
		}
	} else if pending.body.Kind != candidateScaleDeviceIssuanceKind || pending.body.Version != 4 || pending.selection != sel {
		return ErrCandidateIssuanceConflict
	}
	return nil
}
func PrepareCandidateScaleDeviceAdmissionIssuance(ctx context.Context, base *CandidateDeltaFixtureReader, initial *CandidateFixtureInput, prior *CandidateScaleAuthorityReceipt, input *CandidateScaleDeviceAdmissionInput, plan *CandidateCutPlan, retained map[nextwire.ObjectID]CandidateFixtureLocator, b CandidateFixtureBudget, limit int) (*VerifiedCandidateIssuance, error) {
	if !prior.valid() || !input.valid() {
		return nil, artifact.ErrInvalid
	}
	intent := input.intent()
	sel, err := candidateDeviceSelectionDigest(intent, &prior.proof.value)
	if err != nil {
		return nil, err
	}
	pending, err := encodeCandidateIssuanceWithSelection(plan, &prior.proof.value, limit, candidateScaleDeviceIssuanceKind, 4, sel)
	if err != nil {
		return nil, err
	}
	return verifyRecoveredCandidateScaleIssuance(ctx, base, initial, prior, intent, pending, retained, b)
}
func VerifyRecoveredCandidateScaleDeviceAdmissionIssuance(ctx context.Context, base *CandidateDeltaFixtureReader, initial *CandidateFixtureInput, prior *CandidateScaleAuthorityReceipt, input *CandidateScaleDeviceAdmissionInput, pending *CandidateIssuance, retained map[nextwire.ObjectID]CandidateFixtureLocator, b CandidateFixtureBudget) (*VerifiedCandidateIssuance, error) {
	if !input.valid() {
		return nil, artifact.ErrInvalid
	}
	return verifyRecoveredCandidateScaleIssuance(ctx, base, initial, prior, input.intent(), pending, retained, b)
}

// CheckPreparedScaleAdmissionSelection is an inexpensive pre-stage
// type/selection check only; the service must still independently
// reverify pending signed objects before publication.
func CheckPreparedScaleAdmissionSelection(p *VerifiedCandidateIssuance, in *CandidateScaleAdmissionInput, prior *CandidateScaleAuthorityReceipt) error {
	if p == nil || p.issuance == nil || in == nil || !prior.valid() {
		return artifact.ErrInvalid
	}
	return candidateCheckPendingSelection(in.intent(), &prior.proof.value, p.issuance)
}
func CheckPreparedScaleDeviceAdmissionSelection(p *VerifiedCandidateIssuance, in *CandidateScaleDeviceAdmissionInput, prior *CandidateScaleAuthorityReceipt) error {
	if p == nil || p.issuance == nil || !in.valid() || !prior.valid() {
		return artifact.ErrInvalid
	}
	return candidateCheckPendingSelection(in.intent(), &prior.proof.value, p.issuance)
}
