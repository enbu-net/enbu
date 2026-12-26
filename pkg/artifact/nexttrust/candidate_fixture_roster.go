package nexttrust

import (
	"bytes"
	"context"
	"crypto/sha256"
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
	rootFingerprint                  [32]byte
	membership                       *candidateRosterMembership
}
type candidateRole struct {
	card           *nextwire.DeviceCard
	person         nextwire.RosterPerson
	positionalPath []nextwire.ObjectID
}

func (s *candidateAuthenticatedScope) close() { clear(s.key); s.key = nil; clear(s.rootFingerprint[:]) }

func candidateDeriveScope(ctx context.Context, reader candidateObjectReader, t *candidateInitialTrust, identity *agefile.HybridIdentity, b CandidateFixtureBudget) (*candidateAuthenticatedScope, *candidateLocatedLeaf, error) {
	root, err := candidateReadTree(ctx, reader, t, b)
	if err != nil {
		return nil, nil, err
	}
	found, err := candidateFindLeaf(ctx, reader, t, root, t.device, b)
	if err != nil {
		return nil, nil, err
	}
	secret, opens, err := candidateOpenRootSecret(t, found, identity)
	if err != nil {
		return nil, nil, err
	}
	defer clear(secret)
	a := t.anchor
	key, err := candidateScopeKey(secret, a.body.Workspace, a.body.Scope, a.body.Keys.Generation)
	if err != nil {
		return nil, nil, err
	}
	scope := &candidateAuthenticatedScope{trust: t, key: key, root: root, roles: make(map[nextwire.DeviceID]*candidateRole), readerHPKEOpens: opens, rootFingerprint: sha256.Sum256(secret)}
	return scope, found, nil
}

func candidateOpenScope(ctx context.Context, reader candidateObjectReader, t *candidateInitialTrust, identity *agefile.HybridIdentity, b CandidateFixtureBudget) (*candidateAuthenticatedScope, error) {
	scope, found, err := candidateDeriveScope(ctx, reader, t, identity, b)
	if err != nil {
		return nil, err
	}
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

func (s *candidateAuthenticatedScope) loadRosterIndex(ctx context.Context, reader candidateObjectReader, b CandidateFixtureBudget) error {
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
	if len(refs) == 0 || len(refs) > b.Payload.MaxItems {
		return nextwire.ErrPayloadBudget
	}
	s.roster = refs
	return nil
}

func (s *candidateAuthenticatedScope) bootstrapRoster(ctx context.Context, reader candidateObjectReader, b CandidateFixtureBudget) error {
	if err := s.loadRosterIndex(ctx, reader, b); err != nil {
		return err
	}
	inventory, err := s.readCompleteRosterInventory(ctx, reader, b)
	if err != nil {
		return err
	}
	t := s.trust
	if t.grant.body.Membership == nil || inventory.Digest() != *t.grant.body.Membership {
		return ErrMembershipCommitment
	}
	s.membership = candidateRosterMembershipFromInventory(inventory)
	return nil
}
func candidateRosterMembershipFromInventory(inventory *nextwire.SuppliedRosterInventory) *candidateRosterMembership {
	return &candidateRosterMembership{initial: inventory, addedDevices: make(map[nextwire.DeviceID]bool), addedLeaves: make(map[uint64]bool)}
}
func (s *candidateAuthenticatedScope) readCompleteRosterInventory(ctx context.Context, reader candidateObjectReader, b CandidateFixtureBudget) (*nextwire.SuppliedRosterInventory, error) {
	refs := s.roster
	// A complete membership baseline needs all exact authenticated pages.
	// This is not the ordinary selected-role path.
	if len(refs) == 0 || len(refs) > b.Payload.MaxItems {
		return nil, nextwire.ErrPayloadBudget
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
			return nil, err
		}
		pages[i] = p
		s.bootstrapPages++
		if len(p) > remaining {
			return nil, nextwire.ErrPayloadBudget
		}
		remaining -= len(p)
	}
	inventory, err := nextwire.IndexedRosterCommitmentInventory(refs, pages, b.Payload.MaxBytes, b.Payload.MaxBytes)
	if err != nil {
		return nil, err
	}
	return inventory, nil
}

func (s *candidateAuthenticatedScope) openRosterPage(ctx context.Context, reader candidateObjectReader, ref *nextwire.RosterRef, b CandidateFixtureBudget) ([]byte, error) {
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

func (s *candidateAuthenticatedScope) roleFor(ctx context.Context, reader candidateObjectReader, device nextwire.DeviceID, found *candidateLocatedLeaf, b CandidateFixtureBudget) (*candidateRole, error) {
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
			if s.trust.pathMode == CandidateFixturePositionalIndexedPath {
				role.positionalPath = make([]nextwire.ObjectID, 0, len(found.path)-1)
				for i := range len(found.path) - 1 {
					role.positionalPath = append(role.positionalPath, found.path[i].seal.Child)
				}
			}
			s.roles[device] = role
			return role, nil
		}
	}
	return nil, artifact.ErrAuthority
}

func (s *candidateAuthenticatedScope) selectedRosterPerson(ctx context.Context, reader candidateObjectReader, id nextwire.PersonID, b CandidateFixtureBudget) (nextwire.RosterPerson, error) {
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
	if err := candidateRosterFences(s.roster, i, people); err != nil {
		return nextwire.RosterPerson{}, err
	}
	j := sort.Search(len(people), func(j int) bool { return bytes.Compare(people[j].ID[:], id[:]) >= 0 })
	if j == len(people) || people[j].ID != id {
		return nextwire.RosterPerson{}, artifact.ErrAuthority
	}
	return people[j], nil
}

// Used only after a separately checked signed successor in the isolated
// admission fixture. Never reapply an initial emergency membership
// commitment to a changed roster. The caller verifies the narrow exact
// old/new index and changed-page transition before returning a result.
func candidateOpenTransitionScope(ctx context.Context, reader candidateObjectReader, t *candidateInitialTrust, identity *agefile.HybridIdentity, b CandidateFixtureBudget) (*candidateAuthenticatedScope, error) {
	if err := candidateCheckIdentity(ctx, reader, t, identity, b); err != nil {
		return nil, err
	}
	scope, found, err := candidateDeriveScope(ctx, reader, t, identity, b)
	if err != nil {
		return nil, err
	}
	if err = scope.loadRosterIndex(ctx, reader, b); err != nil {
		scope.close()
		return nil, err
	}
	if _, err = scope.roleFor(ctx, reader, t.device, found, b); err != nil {
		scope.close()
		return nil, err
	}
	return scope, nil
}

func candidateRosterFences(refs []nextwire.RosterRef, i int, people []nextwire.RosterPerson) error {
	if len(people) == 0 || people[0].ID != refs[i].First {
		return ErrReference
	}
	if i+1 < len(refs) && bytes.Compare(people[len(people)-1].ID[:], refs[i+1].First[:]) >= 0 {
		return ErrReference
	}
	return nil
}
