package nexttrust

import (
	"bytes"
	"context"
	"crypto/sha512"
	"reflect"

	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
)

type candidateRosterPageEditObservation struct {
	changed, retained, wraps int
}
type candidateRosterOldPageKeys struct {
	keys   [][]byte
	hashes map[[48]byte]bool
	pages  map[nextwire.ObjectID]bool
}

func (p *candidateRosterOldPageKeys) close() {
	for _, k := range p.keys {
		clear(k)
	}
}
func candidateReadRosterOldKeys(old *candidateAuthenticatedScope) (*candidateRosterOldPageKeys, error) {
	p := &candidateRosterOldPageKeys{keys: make([][]byte, len(old.roster)), hashes: make(map[[48]byte]bool, len(old.roster)), pages: make(map[nextwire.ObjectID]bool, len(old.roster))}
	keep := false
	defer func() {
		if !keep {
			p.close()
		}
	}()
	for i := range old.roster {
		ref := &old.roster[i]
		key, err := candidateUnwrapRosterKey(old, ref)
		if err != nil {
			return nil, err
		}
		p.keys[i] = key
		p.hashes[sha512.Sum384(key)] = true
		p.pages[ref.Page] = true
	}
	keep = true
	return p, nil
}

// Verify all exact index envelopes, but fetch only the old affected
// plaintext page and its expected changed/split new pages. Unchanged
// refs retain exact ciphertext IDs and page key bytes; object existence
// in a provider retained root is deliberately a separate obligation.
func candidateVerifyRosterPageEdit(ctx context.Context, reader candidateObjectReader, old, next *candidateAuthenticatedScope, edit *candidateRosterPageEdit, b CandidateFixtureBudget) (*candidateRosterPageEditObservation, error) {
	if err := candidateRosterPageGeneration(old, edit.mode, next.trust.anchor.body.Keys.Generation, next.key); err != nil {
		return nil, err
	}
	index, changed, err := candidateRosterEditExpected(ctx, reader, old, edit, b)
	if err != nil {
		return nil, err
	}
	if len(next.roster) != len(old.roster)-1+len(changed) {
		return nil, ErrCandidateMembershipTransition
	}
	keys, err := candidateReadRosterOldKeys(old)
	if err != nil {
		return nil, err
	}
	defer keys.close()
	newKeys := make(map[[48]byte]bool, len(changed))
	for i := range next.roster {
		if i >= index && i < index+len(changed) {
			if err = candidateVerifyChangedRosterPage(ctx, reader, next, i, changed[i-index], keys, newKeys, b); err != nil {
				return nil, err
			}
			continue
		}
		j := i
		if i >= index+len(changed) {
			j = i - len(changed) + 1
		}
		if err = candidateVerifyRetainedRosterPage(&old.roster[j], next, &next.roster[i], keys.keys[j]); err != nil {
			return nil, err
		}
	}
	return &candidateRosterPageEditObservation{changed: len(changed), retained: len(old.roster) - 1, wraps: len(old.roster) + len(next.roster)}, nil
}
func candidateVerifyChangedRosterPage(ctx context.Context, reader candidateObjectReader, next *candidateAuthenticatedScope, index int, expected []nextwire.RosterPerson, old *candidateRosterOldPageKeys, newKeys map[[48]byte]bool, b CandidateFixtureBudget) error {
	ref := &next.roster[index]
	if len(expected) == 0 || ref.First != expected[0].ID || old.pages[ref.Page] {
		return ErrCandidateMembershipTransition
	}
	key, err := candidateUnwrapRosterKey(next, ref)
	if err != nil {
		return err
	}
	defer clear(key)
	hash := sha512.Sum384(key)
	if old.hashes[hash] || newKeys[hash] {
		return ErrCandidateMembershipTransition
	}
	newKeys[hash] = true
	actual, err := candidatePagePeople(ctx, reader, next, index, b)
	if err != nil {
		return err
	}
	if !reflect.DeepEqual(expected, actual) {
		return ErrCandidateMembershipTransition
	}
	return nil
}
func candidateVerifyRetainedRosterPage(old *nextwire.RosterRef, next *candidateAuthenticatedScope, ref *nextwire.RosterRef, oldKey []byte) error {
	if old.First != ref.First || old.Page != ref.Page {
		return ErrCandidateMembershipTransition
	}
	key, err := candidateUnwrapRosterKey(next, ref)
	if err != nil {
		return err
	}
	defer clear(key)
	if !bytes.Equal(oldKey, key) {
		return ErrCandidateMembershipTransition
	}
	return nil
}
