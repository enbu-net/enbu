package nexttrust

import (
	"bytes"
	"context"
	"slices"

	agefile "filippo.io/age"
	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
	"github.com/enbu-net/enbu/pkg/secretmem"
)

type CandidateAuthoredPromotionInput struct {
	Request             CandidateWriterPromotionInput
	Cut                 CandidateFixtureCut
	ParticipantIdentity *agefile.HybridIdentity
}
type CandidateAuthoredPromotionObservation struct {
	Promotion                *CandidateFixtureAdmissionObservation
	OldApproval, NewApproval nextwire.ApprovalID
	Writer, HistoryCarried   bool
}

// CheckCandidateAuthoredPromotion actually opens both old/current
// reader paths and new Writer role, verifies unchanged root/scope key,
// exact prior+new approval and unchanged data/history projection.
func CheckCandidateAuthoredPromotion(ctx context.Context, source candidateFixtureSource, in *CandidateAuthoredPromotionInput, b CandidateFixtureBudget) (*CandidateAuthoredPromotionObservation, error) {
	if source == nil || in == nil || in.ParticipantIdentity == nil {
		return nil, artifact.ErrInvalid
	}
	return secretmem.Run(func() (*CandidateAuthoredPromotionObservation, error) {
		reader, err := source.candidateOperation()
		if err != nil {
			return nil, err
		}
		base, err := candidateOpenPromotionBase(ctx, reader, &in.Request, b)
		if err != nil {
			return nil, err
		}
		defer base.scope.close()
		checked, err := candidateCheckPromotionTransition(ctx, reader, base, in, b)
		if err != nil {
			return nil, err
		}
		defer checked.scope.close()
		role, err := checked.scope.roleFor(ctx, reader, base.device, nil, b)
		if err != nil {
			return nil, err
		}
		return &CandidateAuthoredPromotionObservation{Promotion: checked.observation, OldApproval: in.Request.ExpectedApproval, NewApproval: role.person.Devices[0].Approval, Writer: true, HistoryCarried: true}, nil
	})
}
func candidateCheckPromotionTransition(ctx context.Context, reader candidateObjectReader, base *candidatePromotionBase, in *CandidateAuthoredPromotionInput, b CandidateFixtureBudget) (*candidateAdmissionChecked, error) {
	old := base.scope
	current := old.trust.anchor
	oldTarget := candidateTransitionTrust(old.trust, current, &in.Request.Previous.Anchor, base.device)
	participant, err := candidateOpenTransitionScope(ctx, reader, oldTarget, in.ParticipantIdentity, b)
	if err != nil {
		return nil, err
	}
	defer participant.close()
	if !bytes.Equal(participant.key, old.key) || participant.rootFingerprint != old.rootFingerprint ||
		!slices.Equal(participant.roles[base.device].person.Rights, []nextwire.RosterRight{nextwire.ReadRight}) {
		return nil, ErrCandidateMembershipTransition
	}
	core, err := replayEpochCore(current, base.snapshot.candidates, nil, b.Replay)
	if err != nil {
		return nil, err
	}
	if len(core.live) != 1 || core.live[0].Value == nil || len(core.applied) != 0 {
		return nil, ErrCandidateCoverageMismatch
	}
	req := &CandidateFixtureAdmissionInput{Initial: in.Request.Admission.First.Initial, Cut: in.Cut, Mode: CandidateFixtureGrantWriter, Participant: base.device, ParticipantIdentity: in.ParticipantIdentity, MaterialReads: []CandidateFixtureMaterialRequest{{Version: core.live[0].Version, Mode: CandidateMaterialFull, Source: CandidateMaterialSuccessorRoot}}}
	got, err := candidateAdmissionStep(ctx, reader, old, base.snapshot, core, req, []*AnchorProof{base.genesis, current}, b)
	if err != nil {
		return nil, err
	}
	keep := false
	defer func() {
		if !keep {
			got.scope.close()
		}
	}()
	if got.scope.trust.anchor.body.History != current.body.History || got.scope.trust.anchor.body.SnapshotDigest != current.body.SnapshotDigest {
		return nil, ErrCandidateHistoryMismatch
	}
	if err := candidateCheckPromotionHistoryCarry(ctx, reader, base, &in.Cut.Snapshot, b); err != nil {
		return nil, err
	}
	role, err := got.scope.roleFor(ctx, reader, base.device, nil, b)
	if err != nil {
		return nil, err
	}
	if !slices.Equal(role.person.Rights, []nextwire.RosterRight{nextwire.ReadRight, nextwire.WriteRight}) ||
		len(role.person.Devices) != 1 || role.person.Devices[0].Approval == in.Request.ExpectedApproval {
		return nil, ErrCandidateMembershipTransition
	}
	keep = true
	return got, nil
}
func candidateCheckPromotionHistoryCarry(ctx context.Context, reader candidateObjectReader, base *candidatePromotionBase, loc *CandidateFixtureLocator, b CandidateFixtureBudget) error {
	for i, id := range []nextwire.ObjectID{base.scope.trust.anchor.body.History, base.historyID} {
		wire, err := reader.Get(ctx, loc, id, b.MaxPackBytes)
		if err != nil {
			return err
		}
		if !bytes.Equal(wire, base.history[i]) {
			return ErrCandidateHistoryMismatch
		}
	}
	return nil
}
