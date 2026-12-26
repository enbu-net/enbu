package nexttrust

import (
	"context"
	"maps"
	"slices"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
	"github.com/enbu-net/enbu/pkg/secretmem"
	"github.com/enbu-net/enbu/pkg/signing"
)

// CandidateScaleAuthorityReceipt exposes only an opaque live verified
// candidate authority proof. It is not deserializable or a production
// newest-head proof; an actual authority identity is needed to reopen.
type CandidateScaleAuthorityReceipt struct {
	proof *candidateScaleAuthorityReceipt
}

func (p *CandidateScaleAuthorityReceipt) valid() bool { return p != nil && p.proof.valid() }
func (p *CandidateScaleAuthorityReceipt) Value() (CandidatePinValue, error) {
	if !p.valid() {
		return CandidatePinValue{}, artifact.ErrInvalid
	}
	return p.proof.value, nil
}

// CheckPathMode binds the explicitly supplied local context to the
// verified candidate mode. No caller can change how its receipt opens.
func (p *CandidateScaleAuthorityReceipt) CheckPathMode(mode CandidateFixturePathMode) error {
	if !p.valid() {
		return artifact.ErrInvalid
	}
	if p.proof.pathMode != mode {
		return ErrCandidatePinIdentity
	}
	return nil
}

type CandidateScaleAdmissionInput struct {
	Approval CandidateReaderApproval
	Slot     uint64
	Person   nextwire.PersonID
	Commits  []CandidateFixtureLocator
}

// CandidateExistingDeviceSelection identifies the explicitly selected
// active device and its current approval within the exact prior person.
type CandidateExistingDeviceSelection struct {
	Device   nextwire.DeviceID
	Approval nextwire.ApprovalID
	Person   nextwire.PersonID
	Slot     uint64
}
type CandidateScaleDeviceAdmissionInput struct {
	Admission CandidateScaleAdmissionInput
	Existing  CandidateExistingDeviceSelection
}

func (in *CandidateScaleDeviceAdmissionInput) valid() bool {
	return in != nil && in.Admission.Person == in.Existing.Person && in.Admission.Slot == in.Existing.Slot && in.Existing.Device != (nextwire.DeviceID{}) && in.Existing.Approval != (nextwire.ApprovalID{})
}

// NewCandidateScaleDeviceAdmissionInput binds the selected verified
// person/seat into the new device intent without separate UI fields.
func NewCandidateScaleDeviceAdmissionInput(approval *CandidateReaderApproval, existing CandidateExistingDeviceSelection, commits []CandidateFixtureLocator) *CandidateScaleDeviceAdmissionInput {
	if approval == nil {
		return nil
	}
	return &CandidateScaleDeviceAdmissionInput{Admission: CandidateScaleAdmissionInput{Approval: *approval, Person: existing.Person, Slot: existing.Slot, Commits: slices.Clone(commits)}, Existing: existing}
}
func (in *CandidateScaleDeviceAdmissionInput) intent() *candidateScaleAdmissionIntent {
	out := in.Admission.intent()
	out.existing = &candidateDeviceAdmissionSelection{device: in.Existing.Device, approval: in.Existing.Approval}
	return out
}

func (in *CandidateScaleAdmissionInput) intent() *candidateScaleAdmissionIntent {
	return &candidateScaleAdmissionIntent{approval: in.Approval, slot: in.Slot, person: in.Person, commits: slices.Clone(in.Commits)}
}

// VerifyCandidateScaleGenesisAuthority starts only from independently
// read actual OCI single-owner genesis/empty material and complete
// emergency membership evidence. No client-asserted inventory accepted.
func VerifyCandidateScaleGenesisAuthority(ctx context.Context, base *CandidateFixtureOCIReader, in *CandidateFixtureInput, coverage *CandidateFixtureLocator, b CandidateFixtureBudget) (*CandidateScaleAuthorityReceipt, error) {
	if base == nil || in == nil || coverage == nil || in.Identity == nil || (in.PathMode != CandidateFixtureDirectPath && in.PathMode != CandidateFixturePositionalIndexedPath) || len(in.Commits) != 0 || in.Cut != nil || len(in.MaterialReads) != 0 {
		return nil, artifact.ErrInvalid
	}
	return secretmem.Run(func() (*CandidateScaleAuthorityReceipt, error) {
		r, err := base.candidateOperation()
		if err != nil {
			return nil, err
		}
		t, err := checkCandidateInitialTrust(ctx, r, in, b)
		if err != nil {
			return nil, err
		}
		if err = candidateGenesisSingleOwner(ctx, r, t, &in.Root, b); err != nil {
			return nil, err
		}
		old, err := candidateOpenMembershipGenesis(ctx, r, in, coverage, t, b)
		if err != nil {
			return nil, err
		}
		defer old.scope.close()
		old.scaleOwners = []CandidateFixtureLocator{in.Anchor}
		verified := map[nextwire.RecordRef]*AnchorProof{t.anchor.ref: t.anchor}
		loc := &CandidateFixtureCut{Anchor: in.Anchor, Snapshot: in.Snapshot, Coverage: *coverage}
		proof, err := candidateMakeScaleAuthorityReceipt(old, verified, loc)
		if err != nil {
			return nil, err
		}
		return &CandidateScaleAuthorityReceipt{proof: proof}, nil
	})
}

// PrepareCandidateScaleAdmission authors an immutable next reader
// admission with the actual reopened prior authority; does not publish,
// change a durable pin, or turn a transport hint into authority evidence.
func PrepareCandidateScaleAdmission(ctx context.Context, base *CandidateDeltaFixtureReader, initial *CandidateFixtureInput, prior *CandidateScaleAuthorityReceipt, input *CandidateScaleAdmissionInput, signer signing.Signer, b CandidateFirstCutBudget) (*CandidateCutPlan, error) {
	if input == nil {
		return nil, artifact.ErrInvalid
	}
	if err := candidateScaleAdmissionCommitCount(len(input.Commits), false, b.Fixture.Replay); err != nil {
		return nil, err
	}
	return prepareCandidateScaleAdmission(ctx, base, initial, prior, input.intent(), signer, b)
}
func PrepareCandidateScaleDeviceAdmission(ctx context.Context, base *CandidateDeltaFixtureReader, initial *CandidateFixtureInput, prior *CandidateScaleAuthorityReceipt, input *CandidateScaleDeviceAdmissionInput, signer signing.Signer, b CandidateFirstCutBudget) (*CandidateCutPlan, error) {
	if !input.valid() {
		return nil, artifact.ErrInvalid
	}
	return prepareCandidateScaleAdmission(ctx, base, initial, prior, input.intent(), signer, b)
}
func prepareCandidateScaleAdmission(ctx context.Context, base *CandidateDeltaFixtureReader, initial *CandidateFixtureInput, prior *CandidateScaleAuthorityReceipt, input *candidateScaleAdmissionIntent, signer signing.Signer, b CandidateFirstCutBudget) (*CandidateCutPlan, error) {
	if base == nil || initial == nil || !prior.valid() || input == nil || signer == nil {
		return nil, artifact.ErrInvalid
	}
	if err := candidateScaleAdmissionCommitBudget(input, b.Fixture.Replay); err != nil {
		return nil, err
	}
	return secretmem.Run(func() (*CandidateCutPlan, error) {
		r, err := base.openScaleOperation(prior.proof, nil)
		if err != nil {
			return nil, err
		}
		old, err := candidateReopenScaleAuthorityReceipt(ctx, r, initial, prior.proof, b.Fixture)
		if err != nil {
			return nil, err
		}
		defer old.scope.close()
		plan, err := candidateAuthorScaleAdmission(ctx, r, old, initial, input, signer, b)
		if err != nil {
			return nil, err
		}
		return &CandidateCutPlan{Cut: plan.Cut, Bundles: plan.Bundles}, nil
	})
}

// VerifyCandidatePublishedScaleAdmission only accepts actual independent
// OCI readback of an exact signed next Anchor, and returns an opaque
// receipt plus a scale-specific local pin successor. A pending in-memory
// overlay cannot invoke this path as a substitute for publication.
func VerifyCandidatePublishedScaleAdmission(ctx context.Context, base *CandidateDeltaFixtureReader, initial *CandidateFixtureInput, prior *CandidateScaleAuthorityReceipt, input *CandidateScaleAdmissionInput, cut *CandidateFixtureCut, b CandidateFixtureBudget) (*CandidatePinReceipt, *CandidateScaleAuthorityReceipt, error) {
	if input == nil {
		return nil, nil, artifact.ErrInvalid
	}
	if err := candidateScaleAdmissionCommitCount(len(input.Commits), false, b.Replay); err != nil {
		return nil, nil, err
	}
	return verifyCandidatePublishedScaleAdmission(ctx, base, initial, prior, input.intent(), cut, b)
}
func VerifyCandidatePublishedScaleDeviceAdmission(ctx context.Context, base *CandidateDeltaFixtureReader, initial *CandidateFixtureInput, prior *CandidateScaleAuthorityReceipt, input *CandidateScaleDeviceAdmissionInput, cut *CandidateFixtureCut, b CandidateFixtureBudget) (*CandidatePinReceipt, *CandidateScaleAuthorityReceipt, error) {
	if !input.valid() {
		return nil, nil, artifact.ErrInvalid
	}
	return verifyCandidatePublishedScaleAdmission(ctx, base, initial, prior, input.intent(), cut, b)
}
func verifyCandidatePublishedScaleAdmission(ctx context.Context, base *CandidateDeltaFixtureReader, initial *CandidateFixtureInput, prior *CandidateScaleAuthorityReceipt, input *candidateScaleAdmissionIntent, cut *CandidateFixtureCut, b CandidateFixtureBudget) (*CandidatePinReceipt, *CandidateScaleAuthorityReceipt, error) {
	checked, err := verifyCandidatePublishedScaleAdmissionChecked(ctx, base, initial, prior, input, cut, b, false)
	if err != nil {
		return nil, nil, err
	}
	return checked.pin, checked.authority, nil
}

type candidateScalePublishedResult struct {
	pin       *CandidatePinReceipt
	authority *CandidateScaleAuthorityReceipt
	session   *candidateOCIReadSession
	cardWire  []byte
}

func verifyCandidatePublishedScaleAdmissionChecked(ctx context.Context, base *CandidateDeltaFixtureReader, initial *CandidateFixtureInput, prior *CandidateScaleAuthorityReceipt, input *candidateScaleAdmissionIntent, cut *CandidateFixtureCut, b CandidateFixtureBudget, capture bool) (*candidateScalePublishedResult, error) {
	if base == nil || initial == nil || !prior.valid() || input == nil || cut == nil {
		return nil, artifact.ErrInvalid
	}
	if err := candidateScaleAdmissionCommitBudget(input, b.Replay); err != nil {
		return nil, err
	}
	if err := candidateValidateScaleRoutes(base, prior.proof, &cut.Anchor); err != nil {
		return nil, err
	}
	return secretmem.Run(func() (*candidateScalePublishedResult, error) {
		verified := maps.Clone(prior.proof.verified)
		r, err := base.candidateSeriesOperation(verified)
		if err != nil {
			return nil, err
		}
		old, err := candidateReopenScaleAuthorityReceipt(ctx, r, initial, prior.proof, b)
		if err != nil {
			return nil, err
		}
		defer old.scope.close()
		delta, ok := r.(*candidateDeltaSession)
		if !ok {
			return nil, artifact.ErrInvalid
		}
		audit := &candidateScalePublishedAuditReader{base: delta, cut: *cut, seen: make(map[CandidateFixtureLocator]map[nextwire.ObjectID]bool)}
		next, err := candidateCheckScaleAdmission(ctx, audit, old, initial, input, cut, b)
		if err != nil {
			return nil, err
		}
		defer next.scope.close()
		if err = audit.complete(); err != nil {
			return nil, err
		}
		return candidateMakePublishedScaleResult(next, verified, cut, prior, input, delta, base, capture)
	})
}
func candidateMakePublishedScaleResult(next *candidateMembershipContext, verified map[nextwire.RecordRef]*AnchorProof, cut *CandidateFixtureCut, prior *CandidateScaleAuthorityReceipt, input *candidateScaleAdmissionIntent, delta *candidateDeltaSession, base *CandidateDeltaFixtureReader, capture bool) (*candidateScalePublishedResult, error) {
	verified[next.scope.trust.anchor.ref] = next.scope.trust.anchor
	proof, err := candidateMakeScaleAuthorityReceipt(next, verified, cut)
	if err != nil {
		return nil, err
	}
	selection, err := candidateDeviceSelectionDigest(input, &prior.proof.value)
	if err != nil {
		return nil, err
	}
	pin := &CandidatePinReceipt{selection: selection, proof: candidatePinSuccessor, value: proof.value, prior: prior.proof.value, cut: *cut, scale: proof}
	if !pin.valid() {
		return nil, artifact.ErrInvalid
	}
	if !capture {
		return &candidateScalePublishedResult{pin: pin, authority: &CandidateScaleAuthorityReceipt{proof: proof}}, nil
	}
	session, ok := delta.reader.(*candidateOCIReadSession)
	if !ok || session.source != base.source {
		return nil, artifact.ErrInvalid
	}
	return &candidateScalePublishedResult{pin: pin, authority: &CandidateScaleAuthorityReceipt{proof: proof}, session: session, cardWire: slices.Clone(next.scope.trust.cardWire)}, nil
}

// ScaleAuthority returns only the actual live authority proof attached
// to a scale-specific independently published pin receipt. Reading a
// persisted pin value does not reconstruct this proof.
func (r *CandidatePinReceipt) ScaleAuthority() (*CandidateScaleAuthorityReceipt, error) {
	if !r.valid() || r.scale == nil {
		return nil, artifact.ErrInvalid
	}
	return &CandidateScaleAuthorityReceipt{proof: r.scale}, nil
}

// SelectCandidateExistingDevice reads only the explicitly requested
// existing active person's current approval from actual verified prior
// authority scope. This is a UI selection helper, not an admission proof.
func SelectCandidateExistingDevice(ctx context.Context, base *CandidateDeltaFixtureReader, initial *CandidateFixtureInput, prior *CandidateScaleAuthorityReceipt, device nextwire.DeviceID, b CandidateFixtureBudget) (*CandidateExistingDeviceSelection, error) {
	if base == nil || initial == nil || !prior.valid() {
		return nil, artifact.ErrInvalid
	}
	return secretmem.Run(func() (*CandidateExistingDeviceSelection, error) {
		r, err := base.openScaleOperation(prior.proof, nil)
		if err != nil {
			return nil, err
		}
		old, err := candidateReopenScaleAuthorityReceipt(ctx, r, initial, prior.proof, b)
		if err != nil {
			return nil, err
		}
		defer old.scope.close()
		role, err := old.scope.roleFor(ctx, r, device, nil, b)
		if err != nil {
			return nil, err
		}
		authority := old.scope.roles[old.scope.trust.device]
		if role.person.Leaf == nil || authority == nil || role.person.ID == authority.person.ID {
			return nil, artifact.ErrAuthority
		}
		for _, d := range role.person.Devices {
			if d.Device == device && d.State == nextwire.ActiveDevice {
				return &CandidateExistingDeviceSelection{Device: d.Device, Approval: d.Approval, Person: role.person.ID, Slot: *role.person.Leaf}, nil
			}
		}
		return nil, artifact.ErrAuthority
	})
}
