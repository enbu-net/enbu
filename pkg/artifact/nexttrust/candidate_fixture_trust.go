package nexttrust

import (
	"context"

	agefile "filippo.io/age"
	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
)

// CandidateFixtureInput is intentionally narrow: external exact genesis,
// one device-signed initial emergency Grant/first Anchor and a local
// reader device with a software identity. All addresses locate read-only fixture objects. No
// caller assertion of authorization, decrypted plaintext or raw scope key.
type CandidateFixtureInput struct {
	Genesis                       nextwire.RecordRef
	Root, Grant, Anchor, Snapshot CandidateFixtureLocator
	Commits                       []CandidateFixtureLocator
	Device                        nextwire.DeviceID
	Identity                      *agefile.HybridIdentity
	Cut                           *CandidateFixtureCut
	PathMode                      CandidateFixturePathMode
	MaterialReads                 []CandidateFixtureMaterialRequest
}

type CandidateFixtureBudget struct {
	MaxRecordBytes, MaxPackBytes int
	MaxTreeDepth                 uint64
	Payload                      nextwire.PayloadBudget
	Replay                       ReplayBudget
	Material                     CandidateFixtureMaterialBudget
}

type candidateInitialTrust struct {
	grant                         *GrantProof
	anchor                        *AnchorProof
	device                        nextwire.DeviceID
	card                          *nextwire.DeviceCard
	cardWire                      []byte
	anchorRoot                    CandidateFixtureLocator
	pathMode                      CandidateFixturePathMode
	pathIndex                     *candidateSparsePathIndex
	positionalIndex               *nextwire.PathIndexPayload
	pathBatches                   int
	pathIndexLoads, pathPageLoads int
	verifiedCards                 map[nextwire.DeviceID]*nextwire.DeviceCard
}

func candidateOwner(loc *CandidateFixtureLocator, owner nextwire.RecordRef, role CandidateFixtureRole) error {
	placement, ok := role.placement()
	if !ok || loc.Role != role || loc.Placement != placement || loc.Owner != owner {
		return ErrReference
	}
	return nil
}
func candidateRecord(ctx context.Context, reader candidateObjectReader, loc *CandidateFixtureLocator, role CandidateFixtureRole, limit int) ([]byte, error) {
	if err := candidateOwner(loc, loc.Owner, role); err != nil {
		return nil, err
	}
	return reader.Get(ctx, loc, loc.Owner.Object, limit)
}

// checkCandidateInitialTrust verifies *actual* exact fixture signed
// records and signatures, not caller-supplied proof objects. This narrow
// initial context has no Root transitions or recovery reviewers. It is
// not a proof of newest live network Root/Grant/Anchor or a durable pin.
func checkCandidateInitialTrust(ctx context.Context, reader candidateObjectReader, in *CandidateFixtureInput, b CandidateFixtureBudget) (*candidateInitialTrust, error) {
	if in == nil || in.Identity == nil {
		return nil, artifact.ErrInvalid
	}
	trust, err := checkCandidatePublicInitialTrust(ctx, reader, in, b)
	if err != nil {
		return nil, err
	}
	if err = candidateCheckIdentity(ctx, reader, trust, in.Identity, b); err != nil {
		return nil, err
	}
	return trust, nil
}

// Public initial signed records can be verified without a private
// Authority recipient, for a distinct recipient-side observation.
func checkCandidatePublicInitialTrust(ctx context.Context, reader candidateObjectReader, in *CandidateFixtureInput, b CandidateFixtureBudget) (*candidateInitialTrust, error) {
	return checkCandidatePublicTrustAtSequence(ctx, reader, in, 0, b)
}

// Only a separate accepted checkpoint witness may supply a nonzero
// sequence. All existing genesis callers continue to require zero.
func checkCandidatePublicTrustAtSequence(ctx context.Context, reader candidateObjectReader, in *CandidateFixtureInput, expectedSequence uint64, b CandidateFixtureBudget) (*candidateInitialTrust, error) {
	if in == nil || in.Root.Owner != in.Genesis {
		return nil, artifact.ErrInvalid
	}
	rootWire, err := candidateRecord(ctx, reader, &in.Root, CandidateFixtureRootRecord, b.MaxRecordBytes)
	if err != nil {
		return nil, err
	}
	root, err := CheckGenesis(in.Genesis, rootWire, b.MaxRecordBytes)
	if err != nil {
		return nil, err
	}
	if root.reviewOnPath || root.number != 0 {
		return nil, ErrHandoverUnsupported
	}
	for _, signer := range root.signers {
		if signer.recovery {
			return nil, ErrHandoverUnsupported
		}
	}
	grantWire, err := candidateRecord(ctx, reader, &in.Grant, CandidateFixtureGrantRecord, b.MaxRecordBytes)
	if err != nil {
		return nil, err
	}
	grant, err := CheckGrant(root, nil, in.Grant.Owner, grantWire, b.MaxRecordBytes)
	if err != nil {
		return nil, err
	}
	if grant.recoveryOnly || grant.body.Base != nil {
		return nil, ErrHandoverUnsupported
	}
	if err := candidateEligible(root, grant); err != nil {
		return nil, err
	}
	cardWire, err := reader.Get(ctx, &in.Grant, nextwire.ObjectID(grant.body.Authority), b.MaxRecordBytes)
	if err != nil {
		return nil, err
	}
	card, device, err := nextwire.DecodeDeviceCard(cardWire, b.MaxRecordBytes)
	if err != nil {
		return nil, err
	}
	if device != grant.body.Authority {
		return nil, artifact.ErrAuthority
	}
	anchorWire, err := candidateRecord(ctx, reader, &in.Anchor, CandidateFixtureAnchorControl, b.MaxRecordBytes)
	if err != nil {
		return nil, err
	}
	anchor, err := CheckAnchor(grant, in.Anchor.Owner, anchorWire, cardWire, b.MaxRecordBytes)
	if err != nil {
		return nil, err
	}
	if anchor.body.Seq != expectedSequence || anchor.body.Keys.Root != root.ref || len(anchor.body.Keys.Recovery) != 0 {
		return nil, ErrHandoverUnsupported
	}
	trust := &candidateInitialTrust{grant: grant, anchor: anchor, device: in.Device, card: card, cardWire: cardWire, anchorRoot: in.Anchor, pathMode: in.PathMode, verifiedCards: make(map[nextwire.DeviceID]*nextwire.DeviceCard)}
	return trust, nil
}

func candidateFetchPack(ctx context.Context, reader candidateObjectReader, loc *CandidateFixtureLocator, anchor *AnchorProof, id nextwire.ObjectID, kind nextwire.ContentKind, limit int) (*nextwire.Pack, error) {
	wire, err := reader.Get(ctx, loc, id, limit)
	if err != nil {
		return nil, err
	}
	return checkExactPack(anchor, id, kind, wire, limit)
}

func candidateEligible(root *RootProof, grant *GrantProof) error {
	carry, err := CheckCarry(nil, root, nil)
	if err != nil {
		return err
	}
	state, err := CheckActivation(carry, grant, nil)
	if err != nil {
		return err
	}
	if state.State() != EligibleGrant {
		return artifact.ErrAuthority
	}
	return nil
}

func candidateCard(ctx context.Context, reader candidateObjectReader, t *candidateInitialTrust, device nextwire.DeviceID, b CandidateFixtureBudget) (*nextwire.DeviceCard, error) {
	if device == t.grant.body.Authority {
		return t.card, nil
	}
	if card, ok := t.verifiedCards[device]; ok {
		return card, nil
	}
	// This initial fixture introduces other cards under its first Anchor.
	// No untrusted global card resolver or old roots are consulted.
	wire, err := reader.Get(ctx, &t.anchorRoot, nextwire.ObjectID(device), b.MaxRecordBytes)
	if err != nil {
		return nil, err
	}
	card, id, err := nextwire.DecodeDeviceCard(wire, b.MaxRecordBytes)
	if err != nil {
		return nil, err
	}
	if id != device {
		return nil, ErrReference
	}
	if t.verifiedCards != nil {
		t.verifiedCards[device] = card
	}
	return card, nil
}

func candidateCheckIdentity(ctx context.Context, reader candidateObjectReader, trust *candidateInitialTrust, identity *agefile.HybridIdentity, b CandidateFixtureBudget) error {
	readerCard, err := candidateCard(ctx, reader, trust, trust.device, b)
	if err != nil {
		return err
	}
	if identity.Recipient().String() != readerCard.Recipient {
		return artifact.ErrAuthority
	}
	return nil
}
