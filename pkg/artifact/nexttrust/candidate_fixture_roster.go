package nexttrust

import (
	"context"
	"slices"

	agefile "filippo.io/age"
	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
)

// candidateAuthenticatedScope is private to the isolated fixture path.
// It is created from actual key-tree unwrap and authenticated roster
// validation, not by converting Supplied* observations or accepting a
// caller's raw scope key/role boolean.
type candidateAuthenticatedScope struct {
	trust  *candidateInitialTrust
	key    []byte
	person nextwire.RosterPerson
}

func (s *candidateAuthenticatedScope) close() { clear(s.key); s.key = nil }
func (s *candidateAuthenticatedScope) writer(id nextwire.DeviceID) bool {
	if s == nil || len(s.key) != 32 || !slices.Contains(s.person.Rights, nextwire.ReadRight) || !slices.Contains(s.person.Rights, nextwire.WriteRight) {
		return false
	}
	for _, d := range s.person.Devices {
		if d.Device == id && d.State == nextwire.ActiveDevice {
			return true
		}
	}
	return false
}

func candidateOpenScope(ctx context.Context, reader *CandidateFixtureReader, t *candidateInitialTrust, identity *agefile.HybridIdentity, b CandidateFixtureBudget) (*candidateAuthenticatedScope, error) {
	secret, personID, err := candidateOpenRootSecret(ctx, reader, t, identity, b)
	if err != nil {
		return nil, err
	}
	defer clear(secret)
	a := t.anchor
	key, err := candidateScopeKey(secret, a.body.Workspace, a.body.Scope, a.body.Keys.Generation)
	if err != nil {
		return nil, err
	}
	person, err := candidateOpenRoster(ctx, reader, t, key, personID, b)
	if err != nil {
		clear(key)
		return nil, err
	}
	return &candidateAuthenticatedScope{trust: t, key: key, person: person}, nil
}

func candidateOpenRoster(ctx context.Context, reader *CandidateFixtureReader, t *candidateInitialTrust, key []byte, personID nextwire.PersonID, b CandidateFixtureBudget) (nextwire.RosterPerson, error) {
	a := t.anchor
	indexPack, err := candidateFetchPack(ctx, reader, &t.anchorRoot, a, a.body.Keys.Roster, nextwire.RosterIndex, b.MaxPackBytes)
	if err != nil {
		return nextwire.RosterPerson{}, err
	}
	indexPlain, err := candidateOpenPack(indexPack, key, b.Payload.MaxBytes)
	if err != nil {
		return nextwire.RosterPerson{}, err
	}
	defer clear(indexPlain)
	refs, err := nextwire.DecodeRosterIndex(indexPlain, b.Payload.MaxBytes)
	if err != nil {
		return nextwire.RosterPerson{}, err
	}
	// Whole roster is checked in the one-person initial fixture. Full
	// multi-person path-index membership and rekey need separate work.
	if len(refs) != 1 {
		return nextwire.RosterPerson{}, ErrHandoverUnsupported
	}
	e := &refs[0]
	pagePack, err := candidateFetchPack(ctx, reader, &t.anchorRoot, a, e.Page, nextwire.RosterPage, b.MaxPackBytes)
	if err != nil {
		return nextwire.RosterPerson{}, err
	}
	pageKey, err := candidateOpenPageKey(key, a.body.Workspace, a.body.Scope, a.body.Keys.Generation, e.Page, e.Key)
	if err != nil {
		return nextwire.RosterPerson{}, err
	}
	defer clear(pageKey)
	pagePlain, err := candidateOpenPack(pagePack, pageKey, b.Payload.MaxBytes)
	if err != nil {
		return nextwire.RosterPerson{}, err
	}
	defer clear(pagePlain)
	digest, err := nextwire.IndexedRosterCommitment(refs, [][]byte{pagePlain}, b.Payload.MaxBytes, b.Payload.MaxBytes)
	if err != nil {
		return nextwire.RosterPerson{}, err
	}
	if t.grant.body.Membership == nil || digest != *t.grant.body.Membership {
		return nextwire.RosterPerson{}, ErrMembershipCommitment
	}
	people, err := nextwire.DecodeRosterPage(pagePlain, b.Payload.MaxBytes)
	if err != nil {
		return nextwire.RosterPerson{}, err
	}
	if len(people) != 1 || people[0].ID != personID || len(people[0].Devices) != 1 || people[0].Devices[0].Device != t.device || people[0].Devices[0].State != nextwire.ActiveDevice || people[0].Leaf == nil || !slices.Contains(people[0].Rights, nextwire.ReadRight) {
		return nextwire.RosterPerson{}, artifact.ErrAuthority
	}
	leaf, err := candidateSeat(ctx, reader, t, b)
	if err != nil {
		return nextwire.RosterPerson{}, err
	}
	if *people[0].Leaf != leaf {
		return nextwire.RosterPerson{}, artifact.ErrAuthority
	}
	return people[0], nil
}
