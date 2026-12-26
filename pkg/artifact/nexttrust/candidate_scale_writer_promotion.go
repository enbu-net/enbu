package nexttrust

import (
	"bytes"
	"context"
	"crypto/rand"
	"maps"
	"slices"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
	"github.com/enbu-net/enbu/pkg/secretmem"
	"github.com/enbu-net/enbu/pkg/signing"
)

// CandidateScaleWriterPromotionInput selects the single active reader
// under the exact verified prior authority position. Multi-device
// reapproval semantics are deliberately not inferred by this candidate.
type CandidateScaleWriterPromotionInput struct {
	Expected CandidatePinValue
	Target   CandidateExistingDeviceSelection
}

func (in *CandidateScaleWriterPromotionInput) valid(prior *CandidateScaleAuthorityReceipt) bool {
	return in != nil && prior.valid() && in.Expected == prior.proof.value &&
		in.Target.Device != (nextwire.DeviceID{}) &&
		in.Target.Person != (nextwire.PersonID{}) &&
		in.Target.Approval != (nextwire.ApprovalID{})
}

// PrepareCandidateScaleWriterPromotion creates the exact roster-only
// authorization transition, preserving all other scope keys and data.
// No Join, user private identity, publication or durable pin movement.
func PrepareCandidateScaleWriterPromotion(ctx context.Context, source *CandidateDeltaFixtureReader, initial *CandidateFixtureInput, prior *CandidateScaleAuthorityReceipt, in *CandidateScaleWriterPromotionInput, signer signing.Signer, b CandidateFirstCutBudget) (*CandidateCutPlan, error) {
	if source == nil || initial == nil || signer == nil || !in.valid(prior) {
		return nil, artifact.ErrInvalid
	}
	target := in.Target
	return secretmem.Run(func() (*CandidateCutPlan, error) {
		r, err := source.openScaleOperation(prior.proof, nil)
		if err != nil {
			return nil, err
		}
		old, err := candidateReopenScaleAuthorityReceipt(ctx, r, initial, prior.proof, b.Fixture)
		if err != nil {
			return nil, err
		}
		defer old.scope.close()
		return candidateAuthorScaleWriterPromotion(ctx, r, old, target, signer, b)
	})
}

func candidateScalePromotionRole(ctx context.Context, reader candidateObjectReader, s *candidateAuthenticatedScope, target CandidateExistingDeviceSelection, b CandidateFixtureBudget) (*candidateRole, error) {
	if s.membership == nil || target.Device == s.trust.device || !s.membership.hasDevice(target.Device) || !s.membership.hasLeaf(target.Slot) {
		return nil, artifact.ErrAuthority
	}
	role, err := s.roleFor(ctx, reader, target.Device, nil, b)
	if err != nil {
		return nil, err
	}
	p := &role.person
	if p.ID != target.Person || p.Leaf == nil || *p.Leaf != target.Slot ||
		len(p.Devices) != 1 || p.Devices[0].Device != target.Device ||
		p.Devices[0].Approval != target.Approval || p.Devices[0].State != nextwire.ActiveDevice ||
		!slices.Equal(p.Rights, []nextwire.RosterRight{nextwire.ReadRight}) {
		return nil, artifact.ErrAuthority
	}
	return role, nil
}

func candidateAuthorScaleWriterPromotion(ctx context.Context, reader candidateObjectReader, old *candidateMembershipContext, target CandidateExistingDeviceSelection, signer signing.Signer, b CandidateFirstCutBudget) (*CandidateCutPlan, error) {
	if err := candidateOrdinaryOpaqueState(old); err != nil {
		return nil, err
	}
	s := old.scope
	if !signer.Public().Equal(s.trust.card.Key) {
		return nil, artifact.ErrAuthority
	}
	if _, err := candidateScalePromotionRole(ctx, reader, s, target, b.Fixture); err != nil {
		return nil, err
	}
	horizon, err := candidateOrdinaryPreservedHorizon(s.trust.anchor)
	if err != nil {
		return nil, err
	}
	var approval nextwire.ApprovalID
	if _, err = rand.Read(approval[:]); err != nil {
		return nil, err
	}
	if approval == (nextwire.ApprovalID{}) || approval == target.Approval {
		return nil, artifact.ErrInvalid
	}
	prev := s.trust.anchor
	keys := prev.body.Keys
	keys.Skips = candidateExpectedSkips(old.anchors, prev.body.Seq+1)
	cut := &nextwire.Anchor{Workspace: prev.body.Workspace, Scope: prev.body.Scope, Grant: prev.grant.ref, Seq: prev.body.Seq + 1, Previous: &prev.ref, Horizon: &horizon, Keys: keys}
	edit := &candidateRosterPageEdit{mode: CandidateMembershipWriterPromotion, person: target.Person, device: target.Device, expectedApproval: target.Approval, nextApproval: approval}
	roster, err := candidateAuthorRosterPageEdit(ctx, reader, s, edit, cut, s.key, b.Fixture)
	if err != nil {
		return nil, err
	}
	cut.Keys.Roster = roster.index
	change := &CandidateMembershipChange{Mode: CandidateMembershipWriterPromotion, Participant: target.Device, ExpectedApproval: target.Approval}
	snap, cov, _, err := candidateAuthorMembershipData(ctx, reader, old, change, cut, s.key, b)
	if err != nil {
		return nil, err
	}
	return candidateSealGenericMembership(ctx, s, cut, roster.introduced, snap, cov, signer, b)
}

// VerifyCandidatePublishedScaleWriterPromotion returns an opaque
// independently checked authority successor, not CandidatePinReceipt:
// this proof-only transition cannot match another issuance kind.
func VerifyCandidatePublishedScaleWriterPromotion(ctx context.Context, source *CandidateDeltaFixtureReader, initial *CandidateFixtureInput, prior *CandidateScaleAuthorityReceipt, in *CandidateScaleWriterPromotionInput, loc *CandidateFixtureCut, b CandidateFixtureBudget) (*CandidateScaleAuthorityReceipt, error) {
	if source == nil || initial == nil || loc == nil || !in.valid(prior) {
		return nil, artifact.ErrInvalid
	}
	if err := candidateValidateScaleRoutes(source, prior.proof, &loc.Anchor); err != nil {
		return nil, err
	}
	target := in.Target
	return secretmem.Run(func() (*CandidateScaleAuthorityReceipt, error) {
		p := prior.proof
		verified := maps.Clone(p.verified)
		r, err := source.candidateSeriesOperation(verified)
		if err != nil {
			return nil, err
		}
		old, err := candidateReopenScaleAuthorityReceipt(ctx, r, initial, p, b)
		if err != nil {
			return nil, err
		}
		defer old.scope.close()
		delta, ok := r.(*candidateDeltaSession)
		if !ok {
			return nil, artifact.ErrInvalid
		}
		audit := &candidateScalePublishedAuditReader{base: delta, cut: *loc, seen: make(map[CandidateFixtureLocator]map[nextwire.ObjectID]bool)}
		next, err := candidateCheckScaleWriterPromotion(ctx, audit, old, initial, target, loc, b)
		if err != nil {
			return nil, err
		}
		defer next.scope.close()
		if err = audit.complete(); err != nil {
			return nil, err
		}
		if err = candidateScalePromotionControlRoot(audit); err != nil {
			return nil, err
		}
		verified[next.scope.trust.anchor.ref] = next.scope.trust.anchor
		proof, err := candidateMakeScaleAuthorityReceipt(next, verified, loc)
		if err != nil {
			return nil, err
		}
		return &CandidateScaleAuthorityReceipt{proof: proof}, nil
	})
}

func candidateScalePromotionKeys(a, b *AnchorProof) bool {
	x, y := &a.body.Keys, &b.body.Keys
	return x.Root == y.Root && x.Generation == y.Generation && x.Roster != y.Roster &&
		x.Seats == y.Seats && x.Tree == y.Tree && x.Paths == y.Paths &&
		len(x.Recovery) == 0 && len(y.Recovery) == 0
}

func candidateCheckScaleWriterPromotion(ctx context.Context, reader candidateObjectReader, old *candidateMembershipContext, initial *CandidateFixtureInput, target CandidateExistingDeviceSelection, loc *CandidateFixtureCut, b CandidateFixtureBudget) (*candidateMembershipContext, error) {
	if err := candidateOrdinaryOpaqueState(old); err != nil {
		return nil, err
	}
	s := old.scope
	before, err := candidateScalePromotionRole(ctx, reader, s, target, b)
	if err != nil {
		return nil, err
	}
	prev := s.trust.anchor
	cut, err := candidateReadExactSuccessor(ctx, reader, s, &loc.Anchor, b)
	if err != nil {
		return nil, err
	}
	horizon, err := candidateOrdinaryPreservedHorizon(prev)
	if err != nil {
		return nil, err
	}
	if !candidateScalePromotionKeys(prev, cut) || cut.body.Horizon == nil || *cut.body.Horizon != horizon || !slices.Equal(cut.body.Keys.Skips, candidateExpectedSkips(old.anchors, cut.body.Seq)) {
		return nil, ErrCandidateMembershipTransition
	}
	trust := candidateTransitionTrust(s.trust, cut, &loc.Anchor, s.trust.device)
	next, err := candidateOpenTransitionScope(ctx, reader, trust, initial.Identity, b)
	if err != nil {
		return nil, err
	}
	keep := false
	defer func() {
		if !keep {
			next.close()
		}
	}()
	if !sameContinuingPerson(s, next) || !bytes.Equal(s.key, next.key) || s.rootFingerprint != next.rootFingerprint {
		return nil, ErrCandidateMembershipTransition
	}
	after, err := next.roleFor(ctx, reader, target.Device, nil, b)
	if err != nil {
		return nil, err
	}
	if !candidateWriterOnly(&before.person, &after.person, target.Device) || after.person.Devices[0].Approval == (nextwire.ApprovalID{}) {
		return nil, ErrCandidateMembershipTransition
	}
	edit := &candidateRosterPageEdit{mode: CandidateMembershipWriterPromotion, person: target.Person, device: target.Device, expectedApproval: target.Approval, nextApproval: after.person.Devices[0].Approval}
	if _, err = candidateVerifyRosterPageEdit(ctx, reader, s, next, edit, b); err != nil {
		return nil, err
	}
	change := &CandidateMembershipChange{Mode: CandidateMembershipWriterPromotion, Participant: target.Device, ExpectedApproval: target.Approval}
	proof, history, err := candidateMembershipData(ctx, reader, old, next, change, loc, false, b)
	if err != nil {
		return nil, err
	}
	next.membership = candidateCloneRosterMembership(s.membership)
	keep = true
	return &candidateMembershipContext{scope: next, snapshot: proof.snapshot, snapshotRoot: loc.Snapshot, anchors: append(slices.Clone(old.anchors), cut.ref), scaleOwners: append(slices.Clone(old.scaleOwners), loc.Anchor), history: history, rekey: old.rekey.clone(), retiredScaleDevices: maps.Clone(old.retiredScaleDevices)}, nil
}
func candidateScalePromotionControlRoot(audit *candidateScalePublishedAuditReader) error {
	session, ok := audit.base.reader.(*candidateOCIReadSession)
	if !ok {
		return artifact.ErrInvalid
	}
	desc := session.manifests[audit.cut.Anchor]
	// one changed roster page, one encrypted roster index bound by the signed Anchor, one Anchor
	if len(desc) != 3 {
		return ErrCandidateIssuanceInventory
	}
	if _, ok = desc[audit.cut.Anchor.Owner.Object]; !ok {
		return ErrCandidateIssuanceInventory
	}
	return nil
}
