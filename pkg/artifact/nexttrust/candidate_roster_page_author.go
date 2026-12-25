package nexttrust

import (
	"bytes"
	"context"
	"crypto/rand"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/internal/nextcandidate"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
)

// candidateAuthorRosterPageEdit consumes one actual current decrypted
// page and all authenticated index key wraps. Unchanged page ciphertext
// is retained by exact ID; new-root ownership remains a separate proof.
func candidateAuthorRosterPageEdit(ctx context.Context, reader candidateObjectReader, old *candidateAuthenticatedScope, edit *candidateRosterPageEdit, cut *nextwire.Anchor, key []byte, b CandidateFixtureBudget) (*candidateRosterPagePlan, error) {
	if old == nil || edit == nil || cut == nil || len(key) != 32 {
		return nil, artifact.ErrInvalid
	}
	if err := candidateRosterPageGeneration(old, edit.mode, cut.Keys.Generation, key); err != nil {
		return nil, err
	}
	index, changed, err := candidateRosterEditExpected(ctx, reader, old, edit, b)
	if err != nil {
		return nil, err
	}
	refs := make([]nextwire.RosterRef, 0, len(old.roster)-1+len(changed))
	plan := &candidateRosterPagePlan{changedPages: len(changed)}
	for i := range old.roster {
		if i == index {
			for _, people := range changed {
				page, ref, err := candidateSealRosterEditedPage(people, cut, key, b)
				if err != nil {
					return nil, err
				}
				plan.introduced = append(plan.introduced, page)
				refs = append(refs, *ref)
			}
			continue
		}
		ref, err := candidateRewrapRetainedRoster(old, &old.roster[i], cut, key)
		if err != nil {
			return nil, err
		}
		refs = append(refs, *ref)
		plan.retained = append(plan.retained, ref.Page)
	}
	plain, err := nextwire.EncodeRosterIndex(refs, b.Payload.MaxBytes)
	if err != nil {
		return nil, err
	}
	defer clear(plain)
	wire, id, err := nextcandidate.SealPack(cut.Workspace, cut.Scope, nextwire.RosterIndex, key, plain, b.Payload.MaxBytes, b.MaxPackBytes)
	if err != nil {
		return nil, err
	}
	plan.index = id
	plan.introduced = append(plan.introduced, wire)
	return plan, nil
}
func candidateSealRosterEditedPage(people []nextwire.RosterPerson, cut *nextwire.Anchor, scopeKey []byte, b CandidateFixtureBudget) ([]byte, *nextwire.RosterRef, error) {
	if len(people) == 0 || len(people) > candidateRosterWriterTarget {
		return nil, nil, artifact.ErrInvalid
	}
	plain, err := nextwire.EncodeRosterPage(people, b.Payload.MaxBytes)
	if err != nil {
		return nil, nil, err
	}
	defer clear(plain)
	key := make([]byte, 32)
	if _, err = rand.Read(key); err != nil {
		return nil, nil, err
	}
	defer clear(key)
	page, id, err := nextcandidate.SealPack(cut.Workspace, cut.Scope, nextwire.RosterPage, key, plain, b.Payload.MaxBytes, b.MaxPackBytes)
	if err != nil {
		return nil, nil, err
	}
	wrap, err := candidateWrapAdmissionPage(scopeKey, key, cut, id)
	if err != nil {
		return nil, nil, err
	}
	return page, &nextwire.RosterRef{First: people[0].ID, Page: id, Key: wrap}, nil
}
func candidateRewrapRetainedRoster(old *candidateAuthenticatedScope, ref *nextwire.RosterRef, cut *nextwire.Anchor, key []byte) (*nextwire.RosterRef, error) {
	plain, err := candidateUnwrapRosterKey(old, ref)
	if err != nil {
		return nil, err
	}
	defer clear(plain)
	if cut.Keys.Generation == old.trust.anchor.body.Keys.Generation {
		return &nextwire.RosterRef{First: ref.First, Page: ref.Page, Key: bytes.Clone(ref.Key)}, nil
	}
	wrap, err := candidateWrapAdmissionPage(key, plain, cut, ref.Page)
	if err != nil {
		return nil, err
	}
	return &nextwire.RosterRef{First: ref.First, Page: ref.Page, Key: wrap}, nil
}

func candidateRosterPageGeneration(old *candidateAuthenticatedScope, mode CandidateMembershipMode, generation uint64, key []byte) error {
	prev := old.trust.anchor.body.Keys.Generation
	if mode == CandidateMembershipWriterPromotion {
		if generation != prev || !bytes.Equal(old.key, key) {
			return ErrCandidateMembershipTransition
		}
		return nil
	}
	if mode != CandidateMembershipReaderAdmission && mode != CandidateMembershipReaderRemoval && mode != candidateMembershipDeviceAdmission {
		return artifact.ErrInvalid
	}
	if prev == ^uint64(0) || generation != prev+1 || bytes.Equal(old.key, key) {
		return ErrCandidateMembershipTransition
	}
	return nil
}
