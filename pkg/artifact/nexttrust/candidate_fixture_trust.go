package nexttrust

import (
	"context"

	agefile "filippo.io/age"
	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
)

// CandidateFixtureInput is intentionally narrow: external exact genesis,
// one device-signed initial emergency Grant/first Anchor and one active
// software device. All addresses locate read-only fixture objects. No
// caller assertion of authorization, decrypted plaintext or raw scope key.
type CandidateFixtureInput struct {
	Genesis                       nextwire.RecordRef
	Root, Grant, Anchor, Snapshot CandidateFixtureLocator
	Commits                       []CandidateFixtureLocator
	Device                        nextwire.DeviceID
	Identity                      *agefile.HybridIdentity
	Cut                           *CandidateFixtureCut
}

type CandidateFixtureBudget struct {
	MaxRecordBytes, MaxPackBytes int
	Payload                      nextwire.PayloadBudget
	Replay                       ReplayBudget
}

type candidateInitialTrust struct {
	grant      *GrantProof
	anchor     *AnchorProof
	device     nextwire.DeviceID
	card       *nextwire.DeviceCard
	cardWire   []byte
	anchorRoot CandidateFixtureLocator
}

func candidateOwner(loc *CandidateFixtureLocator, owner nextwire.RecordRef, role CandidateFixtureRole) error {
	placement, ok := role.placement()
	if !ok || loc.Role != role || loc.Placement != placement || loc.Owner != owner {
		return ErrReference
	}
	return nil
}
func candidateRecord(ctx context.Context, reader *CandidateFixtureReader, loc *CandidateFixtureLocator, role CandidateFixtureRole, limit int) ([]byte, error) {
	if err := candidateOwner(loc, loc.Owner, role); err != nil {
		return nil, err
	}
	return reader.Get(ctx, loc, loc.Owner.Object, limit)
}

// checkCandidateInitialTrust verifies *actual* exact fixture signed
// records and signatures, not caller-supplied proof objects. This narrow
// initial context has no Root transitions or recovery reviewers. It is
// not a proof of newest live network Root/Grant/Anchor or a durable pin.
func checkCandidateInitialTrust(ctx context.Context, reader *CandidateFixtureReader, in *CandidateFixtureInput, b CandidateFixtureBudget) (*candidateInitialTrust, error) {
	if in.Identity == nil || in.Root.Owner != in.Genesis {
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
	if grant.recoveryOnly || grant.body.Base != nil || grant.body.Authority != in.Device {
		return nil, ErrHandoverUnsupported
	}
	if err := candidateEligible(root, grant); err != nil {
		return nil, err
	}
	cardWire, err := reader.Get(ctx, &in.Grant, nextwire.ObjectID(in.Device), b.MaxRecordBytes)
	if err != nil {
		return nil, err
	}
	card, device, err := nextwire.DecodeDeviceCard(cardWire, b.MaxRecordBytes)
	if err != nil {
		return nil, err
	}
	if device != in.Device || in.Identity.Recipient().String() != card.Recipient {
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
	if anchor.body.Seq != 0 || anchor.body.Keys.Root != root.ref || len(anchor.body.Keys.Recovery) != 0 {
		return nil, ErrHandoverUnsupported
	}
	return &candidateInitialTrust{grant: grant, anchor: anchor, device: device, card: card, cardWire: cardWire, anchorRoot: in.Anchor}, nil
}

func candidateFetchPack(ctx context.Context, reader *CandidateFixtureReader, loc *CandidateFixtureLocator, anchor *AnchorProof, id nextwire.ObjectID, kind nextwire.ContentKind, limit int) (*nextwire.Pack, error) {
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
