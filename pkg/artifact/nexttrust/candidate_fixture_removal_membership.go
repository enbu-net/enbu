package nexttrust

import (
	"bytes"
	"context"
	"errors"
	"reflect"
	"slices"

	"github.com/enbu-net/enbu/pkg/age"
	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
)

func candidateVerifyRemovedPerson(ctx context.Context, reader candidateObjectReader, old *candidateRemovalInitial, newScope *candidateAuthenticatedScope, in *CandidateFixtureRemovalInput, b CandidateFixtureBudget) error {
	return candidateVerifyRemovedRole(ctx, reader, old.continuing, newScope, old.removed.roles[in.Removed], in.Removed, b)
}
func candidateVerifyRemovedRole(ctx context.Context, reader candidateObjectReader, old, newScope *candidateAuthenticatedScope, observed *candidateRole, removed nextwire.DeviceID, b CandidateFixtureBudget) error {
	if observed == nil || len(observed.person.Devices) != 1 || observed.person.Devices[0].Device != removed || !slices.Contains(observed.person.Rights, nextwire.ReadRight) {
		return ErrCandidateMembershipTransition
	}
	page, err := candidateChangedPage(old, newScope)
	if err != nil {
		return err
	}
	if err := candidateCheckPageKeys(old, newScope, page); err != nil {
		return err
	}
	if page > 0 && old.roster[page].First != newScope.roster[page].First {
		if _, err := candidatePagePeople(ctx, reader, newScope, page-1, b); err != nil {
			return err
		}
	}
	before, err := candidatePagePeople(ctx, reader, old, page, b)
	if err != nil {
		return err
	}
	after, err := candidatePagePeople(ctx, reader, newScope, page, b)
	if err != nil {
		return err
	}
	if len(before) != len(after)+1 {
		return ErrCandidateMembershipTransition
	}
	expected := make([]nextwire.RosterPerson, 0, len(after))
	found := false
	for i := range before {
		p := &before[i]
		if p.ID == observed.person.ID {
			if found || !reflect.DeepEqual(p, &observed.person) {
				return ErrCandidateMembershipTransition
			}
			found = true
		} else {
			expected = append(expected, *p)
		}
	}
	if !found || !reflect.DeepEqual(expected, after) {
		return ErrCandidateMembershipTransition
	}
	// Signed seat index and selected exact page must deny the removed
	// device (not merely a network failure or unavailable card).
	_, err = candidateSeat(ctx, reader, newScope.trust, removed, b)
	if !errors.Is(err, artifact.ErrAuthority) {
		if err != nil {
			return err
		}
		return ErrCandidateMembershipTransition
	}
	return nil
}

// ErrCandidateRemovedLeafRetained identifies the narrow cryptographic
// failure independently of an ordinary roster transition mismatch.
var ErrCandidateRemovedLeafRetained = errors.New("candidate removal still exposes a new tree leaf or seal to the old identity")

// A seat/roster denial alone is not cryptographic revocation: an old
// leaf could still receive the new root. For this bounded direct
// one-level fixture, independently reopen the removed leaf secret,
// attempt every new root seal with it, and check every reachable leaf
// wrap. These are actual key-open checks, not a general deep-tree proof.
func candidateVerifyRemovedLeaf(ctx context.Context, reader candidateObjectReader, old *candidateRemovalInitial, newScope *candidateAuthenticatedScope, in *CandidateFixtureRemovalInput, b CandidateFixtureBudget) error {
	if old.removed.root.Level != 1 || newScope.root.Level != 1 {
		return ErrHandoverUnsupported
	}
	found, err := candidateFindLeaf(ctx, reader, old.removed.trust, old.removed.root, in.Removed, b)
	if err != nil {
		return err
	}
	secret, err := age.Decrypt(found.wrap, in.RemovedIdentity)
	if err != nil {
		return err
	}
	defer clear(secret)
	for i := range newScope.root.Seals {
		seal := &newScope.root.Seals[i]
		step := candidateTreeStep{seal: seal, generation: newScope.root.Generation, level: 1, index: 0}
		if parent, err := candidateOpenParent(newScope.trust, &step, secret, found.leaf.Public); err == nil {
			clear(parent)
			return ErrCandidateRemovedLeafRetained
		}
		if err := candidateRejectRemovedLeafWrap(ctx, reader, newScope, seal, found.leaf.Public, in, b); err != nil {
			return err
		}
	}
	return nil
}
func candidateRejectRemovedLeafWrap(ctx context.Context, reader candidateObjectReader, s *candidateAuthenticatedScope, seal *candidateChildSeal, oldPublic []byte, in *CandidateFixtureRemovalInput, b CandidateFixtureBudget) error {
	pack, err := candidateFetchPack(ctx, reader, &s.trust.anchorRoot, s.trust.anchor, seal.Child, nextwire.TreeLeaf, b.MaxPackBytes)
	if err != nil {
		return err
	}
	var leaf candidateTreeLeaf
	if err := artifact.DecodeBounded(pack.Payload, &leaf, b.Payload.MaxBytes); err != nil {
		return err
	}
	if leaf.Index != seal.Slot || leaf.MadeBy != s.trust.grant.body.Authority || len(leaf.Wraps) == 0 || len(leaf.Public) == 0 || bytes.Equal(leaf.Public, oldPublic) {
		return ErrCandidateRemovedLeafRetained
	}
	seen := make(map[nextwire.DeviceID]bool, len(leaf.Wraps))
	for i := range leaf.Wraps {
		w := &leaf.Wraps[i]
		if w.Device == in.Removed || seen[w.Device] || len(w.Wrap) == 0 {
			return ErrCandidateRemovedLeafRetained
		}
		seen[w.Device] = true
		// Even a mislabeled recipient must not decrypt with the removed
		// identity. No reliance on the unauthenticated label alone.
		if secret, err := age.Decrypt(w.Wrap, in.RemovedIdentity); err == nil {
			clear(secret)
			return ErrCandidateRemovedLeafRetained
		}
	}
	return nil
}
