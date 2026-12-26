package nexttrust

import (
	"context"
	"crypto/sha512"
	"maps"
	"slices"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
	"github.com/enbu-net/enbu/pkg/secretmem"
	"github.com/enbu-net/enbu/pkg/signing"
)

// RecoverCandidateMemberPending interprets raw file bytes only with a
// separately verified current exact accepted public witness and actual
// member recipient identity. No private signer required; the same
// canonical original local intent signature is checked under actual
// selected own card. Malformed or stale data grants no capability.
func RecoverCandidateMemberPending(ctx context.Context, source *CandidateDeltaFixtureReader, a *CandidateScaleMemberPublicationAccess, wire []byte, b CandidateCreationBudget, limit int) (*VerifiedCandidateMemberPending, error) {
	if source == nil || a == nil || !a.Witness.valid() || a.Identity == nil {
		return nil, artifact.ErrInvalid
	}
	frame, body, err := decodeCandidateMemberPending(wire, limit)
	if err != nil {
		return nil, err
	}
	if err = candidateMemberPendingAccess(body, a, b); err != nil {
		return nil, err
	}
	transcript, err := candidateMemberPendingTranscriptBytes(frame.Body)
	if err != nil {
		return nil, err
	}
	return secretmem.Run(func() (*VerifiedCandidateMemberPending, error) {
		reader, scope, err := candidateOpenMemberPendingReader(ctx, source, a, b.Fixture)
		if err != nil {
			return nil, err
		}
		defer scope.close()
		role := scope.roles[a.Device]
		if err = signing.Verify(role.card.Key, candidateMemberPendingDomain, transcript, frame.Signature); err != nil {
			return nil, err
		}
		prepared, err := candidateRecoverMemberPrepared(ctx, reader, scope, a, body, b)
		if err != nil {
			return nil, err
		}
		return &VerifiedCandidateMemberPending{wire: slices.Clone(wire), prepared: prepared}, nil
	})
}

func candidateMemberPendingAccess(body *candidateMemberPendingBody, a *CandidateScaleMemberPublicationAccess, b CandidateCreationBudget) error {
	w := a.Witness
	if body.Position != a.Expected || body.Position != w.position || body.Device != a.Device || body.Mode != w.mode ||
		body.Root.locator() != a.Root || body.Grant.locator() != a.Grant || a.Genesis != body.Position.Root ||
		body.Anchor.locator() != w.anchor || body.Snapshot.locator() != w.snapshot || len(body.Owners) != len(w.owners) {
		return ErrCandidatePinIdentity
	}
	for i := range body.Owners {
		loc := body.Owners[i].Location.locator()
		proof := w.verified[loc.Owner]
		if w.owners[loc.Owner] != loc || !proof.valid() || proof.body.Seq != uint64(i) {
			return ErrReference
		}
	}
	if len(body.Selected) >= b.Fixture.Replay.MaxCommits || b.MaxPlanBytes <= 0 || b.MaxChunks < 0 || b.MaxChunks > 4096 || len(body.Objects)-2 > b.MaxChunks {
		return nextwire.ErrPayloadBudget
	}
	remaining := b.MaxPlanBytes
	for _, raw := range body.Objects {
		if len(raw) > remaining {
			return nextwire.ErrPayloadBudget
		}
		remaining -= len(raw)
	}
	return nil
}

func candidateOpenMemberPendingReader(ctx context.Context, source *CandidateDeltaFixtureReader, a *CandidateScaleMemberPublicationAccess, b CandidateFixtureBudget) (*candidateDeltaSession, *candidateAuthenticatedScope, error) {
	if source == nil || a == nil || !a.Witness.valid() || a.Identity == nil || a.Expected != a.Witness.position {
		return nil, nil, artifact.ErrInvalid
	}
	w := a.Witness
	if err := candidateValidatePublicOwnerRoutes(source, w.owners, w.verified, nil); err != nil {
		return nil, nil, err
	}
	r, err := source.candidateSeriesOperation(maps.Clone(w.verified))
	if err != nil {
		return nil, nil, err
	}
	reader, ok := r.(*candidateDeltaSession)
	if !ok {
		return nil, nil, artifact.ErrInvalid
	}
	in := &CandidateScaleMemberWriterInput{Genesis: a.Genesis, Root: a.Root, Grant: a.Grant, Witness: w, Expected: a.Expected, Device: a.Device, Identity: a.Identity}
	scope, err := candidateOpenScaleMemberScope(ctx, reader, in, b)
	if err != nil {
		return nil, nil, err
	}
	role := scope.roles[a.Device]
	if role == nil || !slices.Contains(role.person.Rights, nextwire.WriteRight) || a.Device == w.position.Device {
		scope.close()
		return nil, nil, artifact.ErrAuthority
	}
	return reader, scope, nil
}
func candidateOpenMemberPendingScope(ctx context.Context, source *CandidateDeltaFixtureReader, a *CandidateScaleMemberPublicationAccess, b CandidateFixtureBudget) (*candidateAuthenticatedScope, error) {
	_, scope, err := candidateOpenMemberPendingReader(ctx, source, a, b)
	return scope, err
}
func candidateRecoverMemberPrepared(ctx context.Context, reader *candidateDeltaSession, scope *candidateAuthenticatedScope, a *CandidateScaleMemberPublicationAccess, body *candidateMemberPendingBody, b CandidateCreationBudget) (*PreparedScaleMemberPublication, error) {
	loc := body.Commit.locator()
	p := &PreparedScaleMemberPublication{position: body.Position, device: body.Device, mode: body.Mode, root: body.Root.locator(), grant: body.Grant.locator(), anchor: body.Anchor.locator(), snapshot: body.Snapshot.locator(), owners: maps.Clone(a.Witness.owners), selected: make([]CandidateFixtureLocator, len(body.Selected)), plan: CandidateMemberCommitPlan{Commit: loc.Owner, Locator: loc, Bundle: CandidateFixtureBundle{Role: CandidateFixtureCommitRoot, Owner: loc.Owner, Objects: body.Objects}}}
	for i := range body.Selected {
		p.selected[i] = body.Selected[i].locator()
	}
	r, err := candidateOpenMemberPublicationReader(reader, p, b, false)
	if err != nil {
		return nil, err
	}
	// Clear artifact IDs were never stored in the local envelope.
	// Independently recover exact signed edit order from actual Changes.
	c, err := candidateCommit(ctx, r, scope, &loc, b.Fixture)
	if err != nil {
		return nil, err
	}
	rec := &c.record
	defer candidateClearMemberEdits(rec.changes.Edits)
	if !rec.valid() || rec.ref != loc.Owner || rec.author != p.device {
		return nil, ErrReference
	}
	p.plan.Versions = make([]nextwire.VersionID, len(rec.changes.Edits))
	for i := range rec.changes.Edits {
		p.plan.Versions[i] = nextwire.VersionID{Artifact: rec.changes.Edits[i].Artifact, Commit: loc.Owner.Statement}
	}
	if err = p.checkAccess(a, b); err != nil {
		return nil, err
	}
	if err = candidateVerifyMemberPublication(ctx, r, scope, a.Witness, p, b); err != nil {
		return nil, err
	}
	if err = r.complete(); err != nil {
		return nil, err
	}
	return p, nil
}

// VerifiedMemberPendingCompletion is only a fresh observed complete
// exact immutable member publication plus exact local signed intent
// bytes digest. It cannot serve as any authority or member pin receipt.
type VerifiedMemberPendingCompletion struct {
	digest [sha512.Size384]byte
	loc    CandidateFixtureLocator
}

func (c *VerifiedMemberPendingCompletion) Matches(raw []byte) bool {
	return c != nil && c.digest != ([sha512.Size384]byte{}) && c.loc.Role == CandidateFixtureCommitRoot && sha512.Sum384(raw) == c.digest
}
func VerifyMemberPendingCompletion(ctx context.Context, source *CandidateDeltaFixtureReader, a *CandidateScaleMemberPublicationAccess, p *VerifiedCandidateMemberPending, b CandidateCreationBudget) (*VerifiedMemberPendingCompletion, error) {
	if p == nil || !p.prepared.valid() || len(p.wire) == 0 {
		return nil, artifact.ErrInvalid
	}
	if err := VerifyPublishedScaleMemberPublication(ctx, source, a, p.prepared, b); err != nil {
		return nil, err
	}
	return &VerifiedMemberPendingCompletion{digest: sha512.Sum384(p.wire), loc: p.prepared.plan.Locator}, nil
}
