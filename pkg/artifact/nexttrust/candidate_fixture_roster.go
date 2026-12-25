package nexttrust

import (
	"bytes"
	"context"
	"slices"
	"sort"

	agefile "filippo.io/age"
	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
)

// Private scope created only by actual reader identity/key unwrap and an
// authenticated emergency roster commitment. No caller-supplied scope
// key, rights, or supplied evidence can construct this type.
type candidateAuthenticatedScope struct {
	trust                            *candidateInitialTrust
	key                              []byte
	root                             *candidateRootTree
	roster                           []nextwire.RosterRef
	roles                            map[nextwire.DeviceID]*candidateRole
	bootstrapPages, rolePages        int
	roleTreeObjects, readerHPKEOpens int
}
type candidateRole struct {
	card   *nextwire.DeviceCard
	person nextwire.RosterPerson
}

func (s *candidateAuthenticatedScope) close() { clear(s.key); s.key = nil }

func candidateOpenScope(ctx context.Context, reader *CandidateFixtureReader, t *candidateInitialTrust, identity *agefile.HybridIdentity, b CandidateFixtureBudget) (*candidateAuthenticatedScope, error) {
	root, err := candidateReadTree(ctx, reader, t, b)
	if err != nil {
		return nil, err
	}
	found, err := candidateFindLeaf(ctx, reader, t, root, t.device, b)
	if err != nil {
		return nil, err
	}
	secret, opens, err := candidateOpenRootSecret(t, found, identity)
	if err != nil {
		return nil, err
	}
	defer clear(secret)
	a := t.anchor
	key, err := candidateScopeKey(secret, a.body.Workspace, a.body.Scope, a.body.Keys.Generation)
	if err != nil {
		return nil, err
	}
	scope := &candidateAuthenticatedScope{trust: t, key: key, root: root, roles: make(map[nextwire.DeviceID]*candidateRole), readerHPKEOpens: opens}
	if err = scope.bootstrapRoster(ctx, reader, b); err != nil {
		scope.close()
		return nil, err
	}
	if _, err = scope.roleFor(ctx, reader, t.device, found, b); err != nil {
		scope.close()
		return nil, err
	}
	return scope, nil
}

func (s *candidateAuthenticatedScope) bootstrapRoster(ctx context.Context, reader *CandidateFixtureReader, b CandidateFixtureBudget) error {
	t := s.trust
	a := t.anchor
	pack, err := candidateFetchPack(ctx, reader, &t.anchorRoot, a, a.body.Keys.Roster, nextwire.RosterIndex, b.MaxPackBytes)
	if err != nil {
		return err
	}
	plain, err := candidateOpenPack(pack, s.key, b.Payload.MaxBytes)
	if err != nil {
		return err
	}
	defer clear(plain)
	refs, err := nextwire.DecodeRosterIndex(plain, b.Payload.MaxBytes)
	if err != nil {
		return err
	}
	// The initial emergency membership commitment needs *all* pages.
	// This is not the path used for an ordinary role lookup.
	if len(refs) == 0 || len(refs) > b.Payload.MaxItems {
		return nextwire.ErrPayloadBudget
	}
	pages := make([][]byte, len(refs))
	defer func() {
		for _, p := range pages {
			clear(p)
		}
	}()
	remaining := b.Payload.MaxBytes
	for i := range refs {
		p, err := s.openRosterPage(ctx, reader, &refs[i], b)
		if err != nil {
			return err
		}
		pages[i] = p
		s.bootstrapPages++
		if len(p) > remaining {
			return nextwire.ErrPayloadBudget
		}
		remaining -= len(p)
	}
	digest, err := nextwire.IndexedRosterCommitment(refs, pages, b.Payload.MaxBytes, b.Payload.MaxBytes)
	if err != nil {
		return err
	}
	if t.grant.body.Membership == nil || digest != *t.grant.body.Membership {
		return ErrMembershipCommitment
	}
	s.roster = refs
	return nil
}

func (s *candidateAuthenticatedScope) openRosterPage(ctx context.Context, reader *CandidateFixtureReader, ref *nextwire.RosterRef, b CandidateFixtureBudget) ([]byte, error) {
	t := s.trust
	a := t.anchor
	pack, err := candidateFetchPack(ctx, reader, &t.anchorRoot, a, ref.Page, nextwire.RosterPage, b.MaxPackBytes)
	if err != nil {
		return nil, err
	}
	key, err := candidateOpenPageKey(s.key, a.body.Workspace, a.body.Scope, a.body.Keys.Generation, ref.Page, ref.Key)
	if err != nil {
		return nil, err
	}
	defer clear(key)
	return candidateOpenPack(pack, key, b.Payload.MaxBytes)
}

func (s *candidateAuthenticatedScope) roleFor(ctx context.Context, reader *CandidateFixtureReader, device nextwire.DeviceID, found *candidateLocatedLeaf, b CandidateFixtureBudget) (*candidateRole, error) {
	if role, ok := s.roles[device]; ok {
		return role, nil
	}
	if found == nil {
		leaf, err := candidateFindLeaf(ctx, reader, s.trust, s.root, device, b)
		if err != nil {
			return nil, err
		}
		found = leaf
	}
	s.roleTreeObjects += len(found.path)
	card, err := candidateCard(ctx, reader, s.trust, device, b)
	if err != nil {
		return nil, err
	}
	person, err := s.selectedRosterPerson(ctx, reader, found.leaf.Person, b)
	if err != nil {
		return nil, err
	}
	if person.Leaf == nil || *person.Leaf != found.leaf.Index || !slices.Contains(person.Rights, nextwire.ReadRight) {
		return nil, artifact.ErrAuthority
	}
	for _, d := range person.Devices {
		if d.Device == device && d.State == nextwire.ActiveDevice {
			role := &candidateRole{card: card, person: person}
			s.roles[device] = role
			return role, nil
		}
	}
	return nil, artifact.ErrAuthority
}

func (s *candidateAuthenticatedScope) selectedRosterPerson(ctx context.Context, reader *CandidateFixtureReader, id nextwire.PersonID, b CandidateFixtureBudget) (nextwire.RosterPerson, error) {
	// Search highest fence <= exact person ID, then only that page.
	i := sort.Search(len(s.roster), func(j int) bool { return bytes.Compare(s.roster[j].First[:], id[:]) > 0 }) - 1
	if i < 0 {
		return nextwire.RosterPerson{}, artifact.ErrAuthority
	}
	p, err := s.openRosterPage(ctx, reader, &s.roster[i], b)
	if err != nil {
		return nextwire.RosterPerson{}, err
	}
	defer clear(p)
	s.rolePages++
	people, err := nextwire.DecodeRosterPage(p, b.Payload.MaxBytes)
	if err != nil {
		return nextwire.RosterPerson{}, err
	}
	if len(people) == 0 || people[0].ID != s.roster[i].First {
		return nextwire.RosterPerson{}, ErrReference
	}
	if i+1 < len(s.roster) && bytes.Compare(people[len(people)-1].ID[:], s.roster[i+1].First[:]) >= 0 {
		return nextwire.RosterPerson{}, ErrReference
	}
	j := sort.Search(len(people), func(j int) bool { return bytes.Compare(people[j].ID[:], id[:]) >= 0 })
	if j == len(people) || people[j].ID != id {
		return nextwire.RosterPerson{}, artifact.ErrAuthority
	}
	return people[j], nil
}
