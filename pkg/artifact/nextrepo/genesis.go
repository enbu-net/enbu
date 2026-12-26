// Package nextrepo prepares isolated candidate-format publication plans.
// Nothing here activates the product's current protocol, writes to a
// transport, persists a device/pin, or claims finalized wire semantics.
package nextrepo

import (
	"context"
	"crypto/rand"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/nexttrust"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
	"github.com/enbu-net/enbu/pkg/secretmem"
	"github.com/enbu-net/enbu/pkg/signing"
)

type CandidateGenesisBudget struct {
	RecordBytes, PackBytes, TotalBytes int
	Payload                            nextwire.PayloadBudget
	PositionalPath                     bool // explicit isolated next wire authoring mode
}
type CandidateGenesisPlan struct {
	Workspace                               nextwire.WorkspaceID
	Scope                                   nextwire.ScopeID
	Device                                  nextwire.DeviceID
	Genesis                                 nextwire.RecordRef
	Root, Grant, Anchor, Snapshot, Coverage nexttrust.CandidateFixtureLocator
	Bundles                                 []nexttrust.CandidateFixtureBundle
	PathMode                                nexttrust.CandidateFixturePathMode
}

type genesisAuthor struct {
	signer    signing.Signer // owned by caller, never returned or closed here
	card      *nextwire.DeviceCard
	cardWire  []byte
	device    nextwire.DeviceID
	scope     nextwire.ScopeID
	workspace nextwire.WorkspaceID
	root      nextwire.RecordRef
	budget    CandidateGenesisBudget
}

// PrepareCandidateGenesis constructs one-device, one-scope software-
// verified candidate-format genesis. The caller owns its signing handle
// and recipient identity. Fresh per-init scope/person/approval/tree/page
// secrets and AEAD nonces are drawn from crypto/rand. The plan contains
// signed public records and encrypted packs only; no keys, plaintext
// roster, identity, transport or persistent state.
func PrepareCandidateGenesis(ctx context.Context, signer signing.Signer, recipient, name string, b CandidateGenesisBudget) (*CandidateGenesisPlan, error) {
	if signer == nil || len(recipient) == 0 || len(recipient) > 16<<10 || len(recipient) > b.RecordBytes || len(name) == 0 || len(name) > 1024 || b.RecordBytes <= 0 || b.PackBytes <= 0 || b.TotalBytes <= 0 || b.Payload.MaxBytes <= 0 || b.Payload.MaxItems < 1 {
		return nil, artifact.ErrInvalid
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return secretmem.Run(func() (*CandidateGenesisPlan, error) { return prepareCandidateGenesis(ctx, signer, recipient, name, b) })
}
func prepareCandidateGenesis(ctx context.Context, signer signing.Signer, recipient, name string, b CandidateGenesisBudget) (*CandidateGenesisPlan, error) {
	cardWire, id, err := nextwire.EncodeDeviceCard(signer.Public(), recipient, b.RecordBytes)
	if err != nil {
		return nil, err
	}
	card, actual, err := nextwire.DecodeDeviceCard(cardWire, b.RecordBytes)
	if err != nil {
		return nil, err
	}
	if actual != id {
		return nil, artifact.ErrInvalid
	}
	a := &genesisAuthor{signer: signer, card: card, cardWire: cardWire, device: id, budget: b}
	if _, err = rand.Read(a.scope[:]); err != nil {
		return nil, err
	}
	rootWire, err := a.makeRoot()
	if err != nil {
		return nil, err
	}
	if err = ctx.Err(); err != nil {
		return nil, err
	}
	return a.finish(ctx, rootWire, name)
}
func (a *genesisAuthor) sign(kind nextwire.StatementKind, body []byte) ([]byte, nextwire.RecordRef, error) {
	sig, err := nextwire.SignStatement(kind, body, a.card, a.signer, a.budget.RecordBytes)
	if err != nil {
		return nil, nextwire.RecordRef{}, err
	}
	return nextwire.EncodeTrustEnvelope(kind, body, []nextwire.Signature{sig}, a.budget.RecordBytes)
}
func (a *genesisAuthor) makeRoot() ([]byte, error) {
	body, _, err := nextwire.EncodeRootBody(&nextwire.Root{Threshold: 1, Signers: []nextwire.RootSigner{{Card: *a.card}}, Directory: a.scope, Grants: []nextwire.RecordRef{}}, a.budget.RecordBytes)
	if err != nil {
		return nil, err
	}
	wire, ref, err := a.sign(nextwire.RootStatement, body)
	if err != nil {
		return nil, err
	}
	a.root = ref
	a.workspace = nextwire.WorkspaceID(ref.Statement[:16])
	return wire, nil
}
func (a *genesisAuthor) makeGrant(membership nextwire.MembershipDigest) ([]byte, nextwire.RecordRef, error) {
	body, _, err := nextwire.EncodeGrantBody(&nextwire.Grant{Workspace: a.workspace, Scope: a.scope, Root: a.root, Term: 1, Authority: a.device, Membership: &membership}, a.budget.RecordBytes)
	if err != nil {
		return nil, nextwire.RecordRef{}, err
	}
	return a.sign(nextwire.GrantStatement, body)
}
func (a *genesisAuthor) finish(ctx context.Context, rootWire []byte, name string) (*CandidateGenesisPlan, error) {
	secret := make([]byte, 32)
	if _, err := rand.Read(secret); err != nil {
		return nil, err
	}
	defer clear(secret)
	key, err := a.scopeKey(secret)
	if err != nil {
		return nil, err
	}
	defer clear(key)
	p := &genesisPacks{a: a, key: key}
	if err = p.makeControl(name, secret); err != nil {
		return nil, err
	}
	grantWire, grant, err := a.makeGrant(p.membership)
	if err != nil {
		return nil, err
	}
	if err = ctx.Err(); err != nil {
		return nil, err
	}
	anchorWire, anchor, err := p.makeAnchor(grant)
	if err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	bundles := []nexttrust.CandidateFixtureBundle{
		{Role: nexttrust.CandidateFixtureRootRecord, Owner: a.root, Objects: [][]byte{rootWire}},
		{Role: nexttrust.CandidateFixtureGrantRecord, Owner: grant, Objects: [][]byte{grantWire, a.cardWire}},
		{Role: nexttrust.CandidateFixtureAnchorControl, Owner: anchor, Objects: append([][]byte{anchorWire}, p.control...)},
		{Role: nexttrust.CandidateFixtureSnapshotRoot, Owner: anchor, Objects: p.snapshot},
		{Role: nexttrust.CandidateFixtureCoverageRoot, Owner: anchor, Objects: [][]byte{p.coverage}},
	}
	// Compute exact fixture locators only; this builds a bounded local
	// immutable in-memory map and performs no publication.
	_, locs, err := nexttrust.BuildCandidateFixtureReader(bundles, nexttrust.CandidateFixtureReaderBudget{MaxRoots: 5, MaxObjects: 32, MaxBytes: a.budget.TotalBytes})
	if err != nil {
		return nil, err
	}
	mode := nexttrust.CandidateFixtureDirectPath
	if a.budget.PositionalPath {
		mode = nexttrust.CandidateFixturePositionalIndexedPath
	}
	return &CandidateGenesisPlan{PathMode: mode, Workspace: a.workspace, Scope: a.scope, Device: a.device, Genesis: a.root, Root: locs[0], Grant: locs[1], Anchor: locs[2], Snapshot: locs[3], Coverage: locs[4], Bundles: bundles}, nil
}
