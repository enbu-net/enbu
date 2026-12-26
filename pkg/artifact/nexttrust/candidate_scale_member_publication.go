package nexttrust

import (
	"bytes"
	"context"
	"maps"
	"slices"

	agefile "filippo.io/age"
	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
	"github.com/enbu-net/enbu/pkg/secretmem"
	"github.com/enbu-net/enbu/pkg/signing"
)

// CandidateScaleMemberPublicationAccess is the explicit exact known
// accepted position and own identity for publication or identical
// retry. No authority private identity or plaintext edit request.
type CandidateScaleMemberPublicationAccess struct {
	Genesis     nextwire.RecordRef
	Root, Grant CandidateFixtureLocator
	Witness     *CandidateScaleMemberWriterWitness
	Expected    CandidatePinValue
	Device      nextwire.DeviceID
	Identity    *agefile.HybridIdentity
}

// PreparedScaleMemberPublication is created only by actual own-member
// preparation and independent reread of its encrypted bytes. It carries
// exact immutable ciphertext and original selected root locators; no
// signer, identity, plaintext, authority receipt or serialized outbox.
type PreparedScaleMemberPublication struct {
	position                      CandidatePinValue
	device                        nextwire.DeviceID
	mode                          CandidateFixturePathMode
	root, grant, anchor, snapshot CandidateFixtureLocator
	owners                        map[nextwire.RecordRef]CandidateFixtureLocator
	selected                      []CandidateFixtureLocator
	plan                          CandidateMemberCommitPlan
}

func (p *PreparedScaleMemberPublication) valid() bool {
	return p != nil && p.position.valid() && p.device != (nextwire.DeviceID{}) &&
		p.device != p.position.Device && p.owners[p.position.Anchor] == p.anchor &&
		candidateScaleReceiptLocator(&p.root, p.position.Root, CandidateFixtureRootRecord) &&
		candidateScaleReceiptLocator(&p.grant, p.position.Grant, CandidateFixtureGrantRecord) &&
		candidateScaleReceiptLocator(&p.anchor, p.position.Anchor, CandidateFixtureAnchorControl) &&
		candidateScaleReceiptLocator(&p.snapshot, p.position.Anchor, CandidateFixtureSnapshotRoot) &&
		candidateScaleReceiptLocator(&p.plan.Locator, p.plan.Commit, CandidateFixtureCommitRoot) &&
		p.plan.Bundle.Owner == p.plan.Commit && p.plan.Bundle.Role == CandidateFixtureCommitRoot &&
		len(p.plan.Bundle.Objects) >= 2 && len(p.plan.Versions) > 0
}

func cloneMemberPublicationBundle(b *CandidateFixtureBundle) CandidateFixtureBundle {
	out := *b
	out.Objects = make([][]byte, len(b.Objects))
	for i, raw := range b.Objects {
		out.Objects[i] = bytes.Clone(raw)
	}
	return out
}

// PublicationBundle returns a detached ciphertext-only copy. Changing
// this copy cannot change the exact prepared root or future retry.
func (p *PreparedScaleMemberPublication) PublicationBundle() (CandidateFixtureBundle, CandidateFixtureLocator, error) {
	if !p.valid() {
		return CandidateFixtureBundle{}, CandidateFixtureLocator{}, artifact.ErrInvalid
	}
	return cloneMemberPublicationBundle(&p.plan.Bundle), p.plan.Locator, nil
}

// Locator returns the exact public immutable root identifier without
// copying or exposing ciphertext. It is not a publication receipt.
func (p *PreparedScaleMemberPublication) Locator() (CandidateFixtureLocator, error) {
	if !p.valid() {
		return CandidateFixtureLocator{}, artifact.ErrInvalid
	}
	return p.plan.Locator, nil
}

// Versions exposes only detached public signed artifact/statement IDs
// in exact edit order, never material or an authority receipt.
func (p *PreparedScaleMemberPublication) Versions() ([]nextwire.VersionID, error) {
	if !p.valid() {
		return nil, artifact.ErrInvalid
	}
	return slices.Clone(p.plan.Versions), nil
}

// PrepareCandidateScaleMemberPublication signs once via the actual
// own-member author, then independently validates pending bytes
// against the exact current role, bases, selected root proof and full
// new material. It never writes to a registry.
func PrepareCandidateScaleMemberPublication(ctx context.Context, source *CandidateDeltaFixtureReader, in *CandidateScaleMemberWriterInput, signer signing.Signer, b CandidateCreationBudget) (*PreparedScaleMemberPublication, error) {
	plan, err := PrepareCandidateScaleMemberCommit(ctx, source, in, signer, b)
	if err != nil {
		return nil, err
	}
	p := &PreparedScaleMemberPublication{position: in.Expected, device: in.Device, mode: in.Witness.mode, root: in.Root, grant: in.Grant, anchor: in.Witness.anchor, snapshot: in.Witness.snapshot, owners: maps.Clone(in.Witness.owners), selected: slices.Clone(in.Selected), plan: CandidateMemberCommitPlan{Commit: plan.Commit, Versions: slices.Clone(plan.Versions), Locator: plan.Locator, Bundle: cloneMemberPublicationBundle(&plan.Bundle)}}
	access := &CandidateScaleMemberPublicationAccess{Genesis: in.Genesis, Root: in.Root, Grant: in.Grant, Witness: in.Witness, Expected: in.Expected, Device: in.Device, Identity: in.Identity}
	if err = CheckPreparedScaleMemberPublication(ctx, source, access, p, b); err != nil {
		return nil, err
	}
	return p, nil
}
func (p *PreparedScaleMemberPublication) checkAccess(a *CandidateScaleMemberPublicationAccess, b CandidateCreationBudget) error {
	if !p.valid() || a == nil || !a.Witness.valid() || a.Identity == nil {
		return artifact.ErrInvalid
	}
	if a.Expected != p.position || a.Witness.position != p.position || a.Device != p.device || a.Genesis != p.position.Root ||
		a.Root != p.root || a.Grant != p.grant || a.Witness.anchor != p.anchor || a.Witness.snapshot != p.snapshot ||
		a.Witness.mode != p.mode || !maps.Equal(a.Witness.owners, p.owners) ||
		!candidateScaleReceiptLocator(&a.Root, p.position.Root, CandidateFixtureRootRecord) ||
		!candidateScaleReceiptLocator(&a.Grant, p.position.Grant, CandidateFixtureGrantRecord) {
		return ErrCandidatePinIdentity
	}
	if len(p.selected) >= b.Fixture.Replay.MaxCommits || len(p.selected) > 4096 || len(p.plan.Versions) > b.Fixture.Replay.MaxVersions || len(p.plan.Versions) > b.Fixture.Payload.MaxItems || len(p.plan.Versions) > 4096 || b.MaxPlanBytes <= 0 || b.MaxChunks < 0 || b.MaxChunks > 4096 || len(p.plan.Bundle.Objects)-2 > b.MaxChunks {
		return nextwire.ErrPayloadBudget
	}
	return nil
}

// CheckPreparedScaleMemberPublication validates exact immutable bytes
// and original source roots before any publication write is allowed.
func CheckPreparedScaleMemberPublication(ctx context.Context, source *CandidateDeltaFixtureReader, a *CandidateScaleMemberPublicationAccess, p *PreparedScaleMemberPublication, b CandidateCreationBudget) error {
	return candidateCheckMemberPublication(ctx, source, a, p, b, false)
}

// VerifyPublishedScaleMemberPublication uses measured actual physical
// root checks and independent whole-Commit material verification. It
// returns no authority/user pin or issuance proof. A nil error means
// the exact requested root was observed complete, not durable future
// provider availability or global newest state.
func VerifyPublishedScaleMemberPublication(ctx context.Context, source *CandidateDeltaFixtureReader, a *CandidateScaleMemberPublicationAccess, p *PreparedScaleMemberPublication, b CandidateCreationBudget) error {
	return candidateCheckMemberPublication(ctx, source, a, p, b, true)
}
func candidateCheckMemberPublication(ctx context.Context, source *CandidateDeltaFixtureReader, a *CandidateScaleMemberPublicationAccess, p *PreparedScaleMemberPublication, b CandidateCreationBudget, published bool) error {
	if source == nil {
		return artifact.ErrInvalid
	}
	if err := p.checkAccess(a, b); err != nil {
		return err
	}
	w := a.Witness
	if err := candidateValidatePublicOwnerRoutes(source, w.owners, w.verified, nil); err != nil {
		return err
	}
	_, err := secretmem.Run(func() (struct{}, error) {
		return struct{}{}, candidateCheckMemberPublicationSecret(ctx, source, a, p, b, published)
	})
	return err
}

func candidateCheckMemberPublicationSecret(ctx context.Context, source *CandidateDeltaFixtureReader, a *CandidateScaleMemberPublicationAccess, p *PreparedScaleMemberPublication, b CandidateCreationBudget, published bool) error {
	w := a.Witness
	base, err := source.candidateSeriesOperation(maps.Clone(w.verified))
	if err != nil {
		return err
	}
	delta, ok := base.(*candidateDeltaSession)
	if !ok {
		return artifact.ErrInvalid
	}
	reader, err := candidateOpenMemberPublicationReader(delta, p, b, published)
	if err != nil {
		return err
	}
	in := &CandidateScaleMemberWriterInput{Genesis: a.Genesis, Root: a.Root, Grant: a.Grant, Witness: w, Expected: a.Expected, Device: a.Device, Identity: a.Identity}
	scope, err := candidateOpenScaleMemberScope(ctx, reader, in, b.Fixture)
	if err != nil {
		return err
	}
	defer scope.close()
	role := scope.roles[p.device]
	if role == nil || !slices.Contains(role.person.Rights, nextwire.WriteRight) {
		return artifact.ErrAuthority
	}
	if err = candidateVerifyMemberPublication(ctx, reader, scope, w, p, b); err != nil {
		return err
	}
	return reader.complete()
}
