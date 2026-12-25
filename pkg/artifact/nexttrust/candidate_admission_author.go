package nexttrust

import (
	"context"
	"crypto/rand"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
	"github.com/enbu-net/enbu/pkg/secretmem"
	"github.com/enbu-net/enbu/pkg/signing"
)

// CandidateReaderAdmissionInput is the exact single-owner genesis,
// one actual direct creation and explicitly compared signed new-person
// join request. The new person is granted read only in this first slice.
type CandidateReaderAdmissionInput struct {
	First    CandidateFirstCutInput
	Approval CandidateReaderApproval
}
type CandidateReaderAdmissionPlan struct {
	Cut         CandidateFixtureCut
	Bundles     []CandidateFixtureBundle
	Join        nextwire.RecordRef
	Participant nextwire.DeviceID
	Generation  uint64
}
type candidateAdmissionAuthorBase struct {
	base     *candidateFirstCutBase
	join     *nextwire.UnverifiedJoinRequest
	cardWire []byte
	people   []nextwire.RosterPerson
}

// PrepareCandidateReaderAdmission signs a local actual one-reader
// admission with fresh root and changed roster-page keys. The caller
// must explicitly supply the verified request identity and comparison
// nonce. No publication, trusted membership or pin mutation occurs.
func PrepareCandidateReaderAdmission(ctx context.Context, source *CandidateFixtureReader, in *CandidateReaderAdmissionInput, signer signing.Signer, b CandidateFirstCutBudget) (*CandidateReaderAdmissionPlan, error) {
	if source == nil || in == nil || signer == nil {
		return nil, artifact.ErrInvalid
	}
	if b.MaxChunks < 0 || b.MaxChunks > 4096 || b.MaxMaterialBytes < 0 || b.MaxPlanBytes <= 0 {
		return nil, nextwire.ErrPayloadBudget
	}
	return secretmem.Run(func() (*CandidateReaderAdmissionPlan, error) {
		reader, err := source.candidateOperation()
		if err != nil {
			return nil, err
		}
		ready, err := candidateOpenAdmissionAuthor(ctx, reader, in, b.Fixture)
		if err != nil {
			return nil, err
		}
		defer ready.base.scope.close()
		var person nextwire.PersonID
		if _, err := rand.Read(person[:]); err != nil {
			return nil, err
		}
		if person == ready.people[0].ID {
			return nil, ErrCandidateMembershipTransition
		}
		member, err := candidateMakeReaderPerson(person, in.Approval.Name, ready.join.Device)
		if err != nil {
			return nil, err
		}
		return candidateAuthorReaderAdmission(ctx, reader, ready, member, &in.First.Commit, signer, b)
	})
}
func candidateOpenAdmissionAuthor(ctx context.Context, reader candidateObjectReader, in *CandidateReaderAdmissionInput, b CandidateFixtureBudget) (*candidateAdmissionAuthorBase, error) {
	base, err := candidateOpenFirstCutBase(ctx, reader, &in.First, b)
	if err != nil {
		return nil, err
	}
	keep := false
	defer func() {
		if !keep {
			base.scope.close()
		}
	}()
	t := base.scope.trust
	if err := candidateGenesisSingleOwner(ctx, reader, t, &in.First.Initial.Root, b); err != nil {
		return nil, err
	}
	if err := candidateGenesisMembership(ctx, reader, base.scope, b); err != nil {
		return nil, err
	}
	join, card, err := candidateVerifyReaderApproval(ctx, reader, base, &in.First, &in.Approval, b)
	if err != nil {
		return nil, err
	}
	people, err := candidatePagePeople(ctx, reader, base.scope, 0, b)
	if err != nil {
		return nil, err
	}
	if len(people) != 1 {
		return nil, ErrHandoverUnsupported
	}
	keep = true
	return &candidateAdmissionAuthorBase{base: base, join: join, cardWire: card, people: people}, nil
}
func candidateMakeReaderPerson(person nextwire.PersonID, name string, device nextwire.DeviceID) (nextwire.RosterPerson, error) {
	var approval nextwire.ApprovalID
	if _, err := rand.Read(approval[:]); err != nil {
		return nextwire.RosterPerson{}, err
	}
	leaf := uint64(1)
	return nextwire.RosterPerson{ID: person, Name: name, Rights: []nextwire.RosterRight{nextwire.ReadRight}, Leaf: &leaf, Devices: []nextwire.RosterDevice{{Device: device, Approval: approval, State: nextwire.ActiveDevice}}}, nil
}
func candidateAuthorReaderAdmission(ctx context.Context, reader candidateObjectReader, ready *candidateAdmissionAuthorBase, member nextwire.RosterPerson, commit *CandidateFixtureLocator, signer signing.Signer, b CandidateFirstCutBudget) (*CandidateReaderAdmissionPlan, error) {
	base := ready.base
	old := base.scope.trust.anchor
	t := base.scope.trust
	if t.device != t.grant.body.Authority || !signer.Public().Equal(t.card.Key) {
		return nil, artifact.ErrAuthority
	}
	rootSecret := make([]byte, 32)
	if _, err := rand.Read(rootSecret); err != nil {
		return nil, err
	}
	defer clear(rootSecret)
	key, err := candidateScopeKey(rootSecret, old.body.Workspace, old.body.Scope, 2)
	if err != nil {
		return nil, err
	}
	defer clear(key)
	if old.body.Keys.Generation != 1 || old.body.Seq != 0 {
		return nil, ErrHandoverUnsupported
	}
	cut := &nextwire.Anchor{Workspace: old.body.Workspace, Scope: old.body.Scope, Grant: old.grant.ref, Seq: 1, Previous: &old.ref, Horizon: &old.ref, Keys: nextwire.KeysHead{Root: old.body.Keys.Root, Recovery: []nextwire.RecoverySeal{}, Generation: 2, Skips: []nextwire.RecordRef{old.ref}}}
	control, err := candidateAuthorAdmissionControl(ctx, reader, ready, &member, cut, rootSecret, key, b.Fixture)
	if err != nil {
		return nil, err
	}
	snap, cov, err := candidateAuthorAdmissionData(ctx, reader, base, commit, cut, key, b)
	if err != nil {
		return nil, err
	}
	return candidateSealAdmission(ctx, ready, cut, control, snap, cov, signer, b)
}
func candidateSealAdmission(ctx context.Context, ready *candidateAdmissionAuthorBase, cut *nextwire.Anchor, control, snapshot [][]byte, cov []byte, signer signing.Signer, b CandidateFirstCutBudget) (*CandidateReaderAdmissionPlan, error) {
	t := ready.base.scope.trust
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
	bundles := []CandidateFixtureBundle{
		{Role: CandidateFixtureAnchorControl, Owner: ref, Objects: append([][]byte{wire}, control...)},
		{Role: CandidateFixtureSnapshotRoot, Owner: ref, Objects: snapshot},
		{Role: CandidateFixtureCoverageRoot, Owner: ref, Objects: [][]byte{cov}},
	}
	_, locs, err := BuildCandidateFixtureReader(bundles, CandidateFixtureReaderBudget{MaxRoots: 3, MaxObjects: b.MaxChunks + 16, MaxBytes: b.MaxPlanBytes})
	if err != nil {
		return nil, err
	}
	return &CandidateReaderAdmissionPlan{Cut: CandidateFixtureCut{Anchor: locs[0], Snapshot: locs[1], Coverage: locs[2]}, Bundles: bundles, Join: ready.join.Ref, Participant: ready.join.Device, Generation: 2}, nil
}
