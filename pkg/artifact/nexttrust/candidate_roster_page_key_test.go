package nexttrust

import (
	"context"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/internal/nextcandidate"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
)

// Deliberately malformed synthetic signed page plan used only to prove
// that an unrelated old live page key is rejected for a changed page.
func candidateReuseDifferentRosterKeyForTest(ctx context.Context, reader candidateObjectReader, old *candidateAuthenticatedScope, edit *candidateRosterPageEdit, cut *nextwire.Anchor, key []byte, plan *candidateRosterPagePlan, b CandidateFixtureBudget) error {
	index, changed, err := candidateRosterEditExpected(ctx, reader, old, edit, b)
	if err != nil {
		return err
	}
	if len(changed) == 0 || len(old.roster) < 2 {
		return artifact.ErrInvalid
	}
	other := (index + 1) % len(old.roster)
	reused, err := candidateUnwrapRosterKey(old, &old.roster[other])
	if err != nil {
		return err
	}
	defer clear(reused)
	p, id, err := nextwire.DecodePack(plan.introduced[len(plan.introduced)-1], b.MaxPackBytes)
	if err != nil {
		return err
	}
	if id != plan.index || p.Content != nextwire.RosterIndex {
		return ErrReference
	}
	plain, err := candidateOpenPack(p, key, b.Payload.MaxBytes)
	if err != nil {
		return err
	}
	defer clear(plain)
	refs, err := nextwire.DecodeRosterIndex(plain, b.Payload.MaxBytes)
	if err != nil {
		return err
	}
	pagePlain, err := nextwire.EncodeRosterPage(changed[0], b.Payload.MaxBytes)
	if err != nil {
		return err
	}
	defer clear(pagePlain)
	page, pageID, err := nextcandidate.SealPack(cut.Workspace, cut.Scope, nextwire.RosterPage, reused, pagePlain, b.Payload.MaxBytes, b.MaxPackBytes)
	if err != nil {
		return err
	}
	wrap, err := candidateWrapAdmissionPage(key, reused, cut, pageID)
	if err != nil {
		return err
	}
	refs[index] = nextwire.RosterRef{First: changed[0][0].ID, Page: pageID, Key: wrap}
	idx, err := nextwire.EncodeRosterIndex(refs, b.Payload.MaxBytes)
	if err != nil {
		return err
	}
	defer clear(idx)
	raw, ref, err := nextcandidate.SealPack(cut.Workspace, cut.Scope, nextwire.RosterIndex, key, idx, b.Payload.MaxBytes, b.MaxPackBytes)
	if err != nil {
		return err
	}
	plan.introduced[0] = page
	plan.introduced[len(plan.introduced)-1] = raw
	plan.index = ref
	return nil
}
