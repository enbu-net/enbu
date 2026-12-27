package nexttrust

import (
	"context"
	"crypto/rand"
	"slices"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
	"github.com/enbu-net/enbu/pkg/secretmem"
	"github.com/enbu-net/enbu/pkg/signing"
)

type CandidateWriterPromotionPlan struct {
	Cut                      CandidateFixtureCut
	Bundles                  []CandidateFixtureBundle
	Participant              nextwire.DeviceID
	OldApproval, NewApproval nextwire.ApprovalID
	Generation               uint64
}

// PrepareCandidateWriterPromotion uses only the actual continuing
// Authority identity, public participant card and explicit approval.
// It never obtains the participant's private age/signing keys. A fresh
// changed page key and approval are generated, but scope/root/tree/
// seats/paths remain exact. No publication or pin change.
func PrepareCandidateWriterPromotion(ctx context.Context, source *CandidateFixtureReader, in *CandidateWriterPromotionInput, signer signing.Signer, b CandidateFirstCutBudget) (*CandidateWriterPromotionPlan, error) {
	if source == nil || in == nil || signer == nil {
		return nil, artifact.ErrInvalid
	}
	if b.MaxChunks < 0 || b.MaxChunks > 4096 || b.MaxMaterialBytes < 0 || b.MaxPlanBytes <= 0 {
		return nil, nextwire.ErrPayloadBudget
	}
	return secretmem.Run(func() (*CandidateWriterPromotionPlan, error) {
		reader, err := source.candidateOperation()
		if err != nil {
			return nil, err
		}
		base, err := candidateOpenPromotionBase(ctx, reader, in, b.Fixture)
		if err != nil {
			return nil, err
		}
		defer base.scope.close()
		t := base.scope.trust
		if t.device != t.grant.body.Authority || !signer.Public().Equal(t.card.Key) {
			return nil, artifact.ErrAuthority
		}
		var approval nextwire.ApprovalID
		if _, err := rand.Read(approval[:]); err != nil {
			return nil, err
		}
		if approval == in.ExpectedApproval {
			return nil, ErrCandidateMembershipTransition
		}
		return candidateAuthorWriterPromotion(ctx, reader, base, in, approval, signer, b)
	})
}
func candidateAuthorWriterPromotion(ctx context.Context, reader candidateObjectReader, base *candidatePromotionBase, in *CandidateWriterPromotionInput, approval nextwire.ApprovalID, signer signing.Signer, b CandidateFirstCutBudget) (*CandidateWriterPromotionPlan, error) {
	s := base.scope
	old := s.trust.anchor
	keys := old.body.Keys
	keys.Skips = []nextwire.RecordRef{old.ref, base.genesis.ref}
	cut := &nextwire.Anchor{Workspace: old.body.Workspace, Scope: old.body.Scope, Grant: old.grant.ref, Seq: 2, Previous: &old.ref, Horizon: &old.ref, History: old.body.History, Keys: keys}
	people, err := candidatePromotedPeople(base, approval)
	if err != nil {
		return nil, err
	}
	roster, err := candidateAuthorMembershipRoster(people, cut, s.key, b.Fixture)
	if err != nil {
		return nil, err
	}
	control, err := candidateCopyPromotionControl(ctx, reader, base, b.Fixture)
	if err != nil {
		return nil, err
	}
	control = append(control, roster...)
	core, err := replayEpochCore(old, base.snapshot.candidates, nil, b.Fixture.Replay)
	if err != nil {
		return nil, err
	}
	snap, cov, err := candidateAuthorProjectionPacks(s, core, cut, b.Fixture)
	if err != nil {
		return nil, err
	}
	chunks, err := candidateAuthorCutChunks(ctx, reader, s, core, &in.Previous.Snapshot, b)
	if err != nil {
		return nil, err
	}
	snapshot := append([][]byte{snap, base.history[0], base.history[1]}, chunks...)
	return candidateSealWriterPromotion(ctx, base, cut, control, snapshot, cov, approval, signer, b)
}
func candidatePromotedPeople(base *candidatePromotionBase, approval nextwire.ApprovalID) ([]nextwire.RosterPerson, error) {
	people := slices.Clone(base.people)
	for i := range people {
		p := &people[i]
		if p.ID != base.participant.person.ID {
			continue
		}
		p.Rights = append(slices.Clone(p.Rights), nextwire.WriteRight)
		p.Devices = slices.Clone(p.Devices)
		p.Devices[0].Approval = approval
		return people, nil
	}
	return nil, ErrCandidateMembershipTransition
}
func candidateCopyPromotionControl(ctx context.Context, reader candidateObjectReader, base *candidatePromotionBase, b CandidateFixtureBudget) ([][]byte, error) {
	s := base.scope
	t := s.trust
	a := t.anchor
	ids := []nextwire.ObjectID{a.body.Keys.Tree, a.body.Keys.Paths, nextwire.ObjectID(base.device)}
	for i := range s.root.Seals {
		ids = append(ids, s.root.Seals[i].Child)
	}
	seatIndex, err := reader.Get(ctx, &t.anchorRoot, a.body.Keys.Seats, b.MaxPackBytes)
	if err != nil {
		return nil, err
	}
	p, err := checkExactPack(a, a.body.Keys.Seats, nextwire.SeatIndex, seatIndex, b.MaxPackBytes)
	if err != nil {
		return nil, err
	}
	refs, err := nextwire.DecodeSeatIndex(p.Payload, b.Payload.MaxBytes)
	if err != nil {
		return nil, err
	}
	if len(refs) != 1 {
		return nil, ErrHandoverUnsupported
	}
	ids = append(ids, refs[0].Page)
	out := [][]byte{seatIndex}
	for _, id := range ids {
		wire, err := reader.Get(ctx, &t.anchorRoot, id, b.MaxPackBytes)
		if err != nil {
			return nil, err
		}
		out = append(out, wire)
	}
	return out, nil
}
func candidateSealWriterPromotion(ctx context.Context, base *candidatePromotionBase, cut *nextwire.Anchor, control, snapshot [][]byte, cov []byte, approval nextwire.ApprovalID, signer signing.Signer, b CandidateFirstCutBudget) (*CandidateWriterPromotionPlan, error) {
	t := base.scope.trust
	body, _, err := nextwire.EncodeAnchorBody(cut, b.Fixture.MaxRecordBytes)
	if err != nil {
		return nil, err
	}
	sig, err := nextwire.SignStatement(nextwire.AnchorStatement, body, t.card, signer, b.Fixture.MaxRecordBytes)
	if err != nil {
		return nil, err
	}
	wire, ref, err := nextwire.EncodeTrustEnvelope(nextwire.AnchorStatement, body, []nextwire.Signature{sig}, b.Fixture.MaxRecordBytes)
	if err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	bundles := []CandidateFixtureBundle{{Role: CandidateFixtureAnchorControl, Owner: ref, Objects: append([][]byte{wire}, control...)}, {Role: CandidateFixtureSnapshotRoot, Owner: ref, Objects: snapshot}, {Role: CandidateFixtureCoverageRoot, Owner: ref, Objects: [][]byte{cov}}}
	_, locs, err := BuildCandidateFixtureReader(bundles, CandidateFixtureReaderBudget{MaxRoots: 3, MaxObjects: b.MaxChunks + 16, MaxBytes: b.MaxPlanBytes})
	if err != nil {
		return nil, err
	}
	return &CandidateWriterPromotionPlan{Cut: CandidateFixtureCut{Anchor: locs[0], Snapshot: locs[1], Coverage: locs[2]}, Bundles: bundles, Participant: base.device, OldApproval: base.participant.person.Devices[0].Approval, NewApproval: approval, Generation: cut.Keys.Generation}, nil
}
