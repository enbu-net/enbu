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

type CandidateMembershipAuthorPlan struct {
	Cut          CandidateFixtureCut
	Bundles      []CandidateFixtureBundle
	Mode         CandidateMembershipMode
	Participant  nextwire.DeviceID
	NewApproval  nextwire.ApprovalID
	Generation   uint64
	RekeyPending bool
}
type candidateMembershipAuthorChange struct {
	people   []nextwire.RosterPerson
	join     *nextwire.UnverifiedJoinRequest
	cardWire []byte
	approval nextwire.ApprovalID
}

// PrepareCandidateMembershipTransition uses the actual live prior
// receipt and verified rooted current state, not a hardcoded sequence.
// This first bounded direct-tree author accepts explicit membership
// intent and one direct edit, with no participant private key or
// remote mutation. Independent issuance verification is still needed.
func PrepareCandidateMembershipTransition(ctx context.Context, source *CandidateFixtureReader, initial *CandidateFixtureInput, coverage *CandidateFixtureLocator, prior *CandidatePinReceipt, change *CandidateMembershipChange, signer signing.Signer, b CandidateFirstCutBudget) (*CandidateMembershipAuthorPlan, error) {
	if source == nil || initial == nil || coverage == nil || !prior.valid() || change == nil || signer == nil {
		return nil, artifact.ErrInvalid
	}
	if b.MaxChunks < 0 || b.MaxChunks > 4096 || b.MaxMaterialBytes < 0 || b.MaxPlanBytes <= 0 {
		return nil, nextwire.ErrPayloadBudget
	}
	return secretmem.Run(func() (*CandidateMembershipAuthorPlan, error) {
		reader, err := source.candidateOperation()
		if err != nil {
			return nil, err
		}
		old, err := candidateOpenMembershipPrior(ctx, reader, initial, coverage, prior, b.Fixture)
		if err != nil {
			return nil, err
		}
		defer old.scope.close()
		if old.scope.trust.device != old.scope.trust.grant.body.Authority || !signer.Public().Equal(old.scope.trust.card.Key) {
			return nil, artifact.ErrAuthority
		}
		return candidateAuthorMembershipTransition(ctx, reader, old, initial, change, signer, b)
	})
}
func candidateAuthorMembershipTransition(ctx context.Context, reader candidateObjectReader, old *candidateMembershipContext, initial *CandidateFixtureInput, change *CandidateMembershipChange, signer signing.Signer, b CandidateFirstCutBudget) (*CandidateMembershipAuthorPlan, error) {
	s := old.scope
	prev := s.trust.anchor
	if change.Mode == CandidateMembershipMaterialRekey {
		return candidateAuthorMembershipRekeyStep(ctx, reader, old, change, signer, b)
	}
	if old.rekey.pending() || change.Participant == s.trust.device || prev.body.Seq >= CandidateBoundedHistoryLimit || len(change.Commits) > 1 {
		return nil, ErrHandoverUnsupported
	}
	mode, err := candidateMembershipMode(change)
	if err != nil {
		return nil, err
	}
	updated, err := candidateAuthorMembershipPeople(ctx, reader, old, initial, change, b.Fixture)
	if err != nil {
		return nil, err
	}
	keys := prev.body.Keys
	keys.Skips = candidateExpectedSkips(old.anchors, prev.body.Seq+1)
	cut := &nextwire.Anchor{Workspace: prev.body.Workspace, Scope: prev.body.Scope, Grant: prev.grant.ref, Seq: prev.body.Seq + 1, Previous: &prev.ref, Horizon: &prev.ref, Keys: keys}
	var secret, key []byte
	if mode == CandidateFixtureAddReader {
		if keys.Generation == ^uint64(0) {
			return nil, ErrHandoverUnsupported
		}
		cut.Keys.Generation++
		secret = make([]byte, 32)
		defer clear(secret)
		if _, err = rand.Read(secret); err != nil {
			return nil, err
		}
		key, err = candidateScopeKey(secret, cut.Workspace, cut.Scope, cut.Keys.Generation)
		if err != nil {
			return nil, err
		}
		defer clear(key)
	} else {
		key = s.key
	}
	control, err := candidateAuthorMembershipControl(ctx, reader, old, updated, cut, secret, key, b.Fixture)
	if err != nil {
		return nil, err
	}
	snapshot, cov, hasBlob, err := candidateAuthorMembershipData(ctx, reader, old, change, cut, key, b)
	if err != nil {
		return nil, err
	}
	plan, err := candidateSealGenericMembership(ctx, s, cut, control, snapshot, cov, signer, b)
	if err != nil {
		return nil, err
	}
	return &CandidateMembershipAuthorPlan{Cut: plan.Cut, Bundles: plan.Bundles, Mode: change.Mode, Participant: change.Participant, NewApproval: updated.approval, Generation: cut.Keys.Generation, RekeyPending: change.Mode == CandidateMembershipReaderRemoval && hasBlob}, nil
}
func candidateAuthorMembershipPeople(ctx context.Context, reader candidateObjectReader, old *candidateMembershipContext, initial *CandidateFixtureInput, change *CandidateMembershipChange, b CandidateFixtureBudget) (*candidateMembershipAuthorChange, error) {
	people := slices.Clone(old.layout.people)
	target := old.scope.roles[change.Participant]
	if change.Mode == CandidateMembershipReaderAdmission {
		if target != nil || len(people) >= 4 {
			return nil, ErrHandoverUnsupported
		}
		join, card, err := candidateVerifyAuthorityJoin(ctx, reader, old.scope.trust, initial.Identity, change.Join, b)
		if err != nil {
			return nil, err
		}
		cards := make([]*nextwire.DeviceCard, 0, len(old.scope.roles))
		for _, role := range old.scope.roles {
			cards = append(cards, role.card)
		}
		if err = candidateDistinctMembershipCard(cards, &join.Request.Card); err != nil {
			return nil, err
		}
		member, err := candidateNewMembershipPerson(people, change.Join.Name, join.Device)
		if err != nil {
			return nil, err
		}
		return &candidateMembershipAuthorChange{people: append(people, member), join: join, cardWire: card, approval: member.Devices[0].Approval}, nil
	}
	if target == nil || len(target.person.Devices) != 1 || target.person.Devices[0].Approval != change.ExpectedApproval {
		return nil, artifact.ErrAuthority
	}
	for i := range people {
		if people[i].ID != target.person.ID {
			continue
		}
		if change.Mode == CandidateMembershipReaderRemoval {
			if len(people) < 2 {
				return nil, artifact.ErrAuthority
			}
			return &candidateMembershipAuthorChange{people: slices.Delete(people, i, i+1)}, nil
		}
		return candidatePromoteMembershipPerson(people, i, change.Participant)
	}
	return nil, artifact.ErrAuthority
}
func candidateNewMembershipPerson(people []nextwire.RosterPerson, name string, device nextwire.DeviceID) (nextwire.RosterPerson, error) {
	var id nextwire.PersonID
	if _, err := rand.Read(id[:]); err != nil {
		return nextwire.RosterPerson{}, err
	}
	used := make(map[uint64]bool, len(people))
	for i := range people {
		p := &people[i]
		if p.ID == id || p.Leaf == nil {
			return nextwire.RosterPerson{}, ErrCandidateMembershipTransition
		}
		used[*p.Leaf] = true
	}
	for leaf := range uint64(4) {
		if used[leaf] {
			continue
		}
		m, err := candidateMakeReaderPerson(id, name, device)
		if err != nil {
			return nextwire.RosterPerson{}, err
		}
		m.Leaf = &leaf
		return m, nil
	}
	return nextwire.RosterPerson{}, ErrHandoverUnsupported
}
func candidatePromoteMembershipPerson(people []nextwire.RosterPerson, i int, device nextwire.DeviceID) (*candidateMembershipAuthorChange, error) {
	old := people[i]
	updated := old
	var approval nextwire.ApprovalID
	if _, err := rand.Read(approval[:]); err != nil {
		return nil, err
	}
	updated.Rights = append(slices.Clone(old.Rights), nextwire.WriteRight)
	updated.Devices = slices.Clone(old.Devices)
	updated.Devices[0].Approval = approval
	if !candidateWriterOnly(&old, &updated, device) {
		return nil, artifact.ErrAuthority
	}
	people[i] = updated
	return &candidateMembershipAuthorChange{people: people, approval: approval}, nil
}
