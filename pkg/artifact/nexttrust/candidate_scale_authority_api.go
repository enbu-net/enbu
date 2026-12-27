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

type CandidateScaleAdmissionInput struct {
	Approval CandidateReaderApproval
	Slot     uint64
	Person   nextwire.PersonID
	Commits  []CandidateFixtureLocator
}

func (in *CandidateScaleAdmissionInput) intent() *candidateScaleAdmissionIntent {
	return &candidateScaleAdmissionIntent{approval: in.Approval, slot: in.Slot, person: in.Person, commits: slices.Clone(in.Commits)}
}

// VerifyCandidateScaleGenesisAuthority starts only from independently
// read actual OCI single-owner genesis/empty material and complete
// emergency membership evidence. No client-asserted inventory accepted.
func VerifyCandidateScaleGenesisAuthority(ctx context.Context, base *CandidateFixtureOCIReader, in *CandidateFixtureInput, coverage *CandidateFixtureLocator, b CandidateFixtureBudget) (*CandidateScaleAuthorityReceipt, error) {
	if base == nil || in == nil || coverage == nil || in.Identity == nil || in.PathMode != CandidateFixtureDirectPath || len(in.Commits) != 0 || in.Cut != nil || len(in.MaterialReads) != 0 {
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
	if base == nil || initial == nil || !prior.valid() || input == nil || signer == nil || len(input.Commits) > 1 {
		return nil, artifact.ErrInvalid
	}
	if err := candidateValidateScaleRoutes(base, prior.proof, nil); err != nil {
		return nil, err
	}
	return secretmem.Run(func() (*CandidateCutPlan, error) {
		r, err := base.candidateSeriesOperation(maps.Clone(prior.proof.verified))
		if err != nil {
			return nil, err
		}
		old, err := candidateReopenScaleAuthorityReceipt(ctx, r, initial, prior.proof, b.Fixture)
		if err != nil {
			return nil, err
		}
		defer old.scope.close()
		plan, err := candidateAuthorScaleAdmission(ctx, r, old, initial, input.intent(), signer, b)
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
	if base == nil || initial == nil || !prior.valid() || input == nil || cut == nil || len(input.Commits) > 1 {
		return nil, nil, artifact.ErrInvalid
	}
	if err := candidateValidateScaleRoutes(base, prior.proof, &cut.Anchor); err != nil {
		return nil, nil, err
	}
	type result struct {
		pin       *CandidatePinReceipt
		authority *CandidateScaleAuthorityReceipt
	}
	checked, err := secretmem.Run(func() (*result, error) {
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
		next, err := candidateCheckScaleAdmission(ctx, audit, old, initial, input.intent(), cut, b)
		if err != nil {
			return nil, err
		}
		defer next.scope.close()
		if err = audit.complete(); err != nil {
			return nil, err
		}
		verified[next.scope.trust.anchor.ref] = next.scope.trust.anchor
		proof, err := candidateMakeScaleAuthorityReceipt(next, verified, cut)
		if err != nil {
			return nil, err
		}
		pin := &CandidatePinReceipt{proof: candidatePinSuccessor, value: proof.value, prior: prior.proof.value, cut: *cut, scale: proof}
		if !pin.valid() {
			return nil, artifact.ErrInvalid
		}
		return &result{pin: pin, authority: &CandidateScaleAuthorityReceipt{proof: proof}}, nil
	})
	if err != nil {
		return nil, nil, err
	}
	return checked.pin, checked.authority, nil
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
