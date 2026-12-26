package nexttrust

import (
	"bytes"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
	"github.com/enbu-net/enbu/pkg/signing"
)

const (
	CandidateSignedCheckpointMaxBytes = 64 << 10
	candidateLocalCheckpointDomain    = "enbu.next.local-checkpoint.v1"
	candidateLocalCheckpointVersion   = 1
	candidateOwnObservedActive        = 1
)

type candidateLocalCheckpointLocator struct {
	_         struct{} `cbor:",toarray"`
	Placement CandidateFixturePlacement
	Role      CandidateFixtureRole
	Owner     nextwire.RecordRef
	Root      CandidateFixtureRootID
	Manifest  CandidateFixtureManifestID
}

func candidateLocalLocator(loc *CandidateFixtureLocator) candidateLocalCheckpointLocator {
	return candidateLocalCheckpointLocator{Placement: loc.Placement, Role: loc.Role, Owner: loc.Owner, Root: loc.Root, Manifest: loc.Manifest}
}
func (l *candidateLocalCheckpointLocator) locator() CandidateFixtureLocator {
	return CandidateFixtureLocator{Placement: l.Placement, Role: l.Role, Owner: l.Owner, Root: l.Root, Manifest: l.Manifest}
}

type candidateLocalCheckpointOwner struct {
	_        struct{} `cbor:",toarray"`
	Sequence uint64
	Location candidateLocalCheckpointLocator
}
type candidateLocalCheckpointBody struct {
	_                struct{} `cbor:",toarray"`
	Version          uint64
	Pin              CandidatePinState
	OwnObserved      uint8
	Anchor, Snapshot candidateLocalCheckpointLocator
	Owners           []candidateLocalCheckpointOwner
}
type candidateLocalCheckpointEnvelope struct {
	_               struct{} `cbor:",toarray"`
	Body, Signature []byte
}

// CandidateSignedLocalCheckpoint is only a local signed observation for
// exact own accepted pinned read. It is not an issuance/activation or
// pin-advance proof, and signing is not monotonic anti-rollback.
type CandidateSignedLocalCheckpoint struct {
	state    *candidateLocalCheckpointBody
	wire     []byte
	prepared *CandidatePinReceipt
}

func (c *CandidateSignedLocalCheckpoint) Wire() ([]byte, error) {
	if c == nil || c.state == nil || len(c.wire) == 0 {
		return nil, artifact.ErrInvalid
	}
	return bytes.Clone(c.wire), nil
}
func (c *CandidateSignedLocalCheckpoint) State() (CandidatePinState, error) {
	if c == nil || c.state == nil || len(c.wire) == 0 {
		return CandidatePinState{}, artifact.ErrInvalid
	}
	return c.state.Pin, nil
}

// PrepareCandidateSignedLocalCheckpoint requires matching independently
// checked pin and authority receipts, the exact actual authority card,
// a checked resulting pin generation and that card's existing signer.
// It stores no raw keys, values, other member identities or rights.
func PrepareCandidateSignedLocalCheckpoint(pin *CandidatePinState, pinReceipt *CandidatePinReceipt, authority *CandidateScaleAuthorityReceipt, cardWire []byte, signer signing.Signer) (*CandidateSignedLocalCheckpoint, error) {
	if !pin.valid() || !pinReceipt.valid() || !authority.valid() || signer == nil || pin.Value != pinReceipt.value || pin.Value != authority.proof.value ||
		pin.LocalGeneration != pin.Value.Sequence+1 || pinReceipt.scale != nil && pinReceipt.scale != authority.proof {
		return nil, artifact.ErrInvalid
	}
	p := authority.proof
	if p.pathMode != CandidateFixtureDirectPath {
		return nil, ErrHandoverUnsupported
	}
	if p.inventory == nil || !p.inventory.hasDevice(p.value.Device) || p.retired[p.value.Device] {
		return nil, artifact.ErrAuthority
	}
	card, device, err := nextwire.DecodeDeviceCard(cardWire, CandidateSignedCheckpointMaxBytes)
	if err != nil {
		return nil, err
	}
	if device != pin.Value.Device || !signer.Public().Equal(card.Key) {
		return nil, artifact.ErrAuthority
	}
	body := &candidateLocalCheckpointBody{Version: candidateLocalCheckpointVersion, Pin: *pin, OwnObserved: candidateOwnObservedActive,
		Anchor: candidateLocalLocator(&p.cut.Anchor), Snapshot: candidateLocalLocator(&p.cut.Snapshot), Owners: make([]candidateLocalCheckpointOwner, len(p.owners))}
	for i := range p.owners {
		body.Owners[i] = candidateLocalCheckpointOwner{Sequence: uint64(i), Location: candidateLocalLocator(&p.owners[i])}
	}
	out, err := signCandidateLocalCheckpoint(body, signer, card)
	if err != nil {
		return nil, err
	}
	out.prepared = pinReceipt
	return out, nil
}
func signCandidateLocalCheckpoint(body *candidateLocalCheckpointBody, signer signing.Signer, card *nextwire.DeviceCard) (*CandidateSignedLocalCheckpoint, error) {
	if err := validateCandidateLocalCheckpoint(body); err != nil {
		return nil, err
	}
	raw, err := artifact.EncodeBounded(body, CandidateSignedCheckpointMaxBytes)
	if err != nil {
		return nil, err
	}
	sig, err := signer.Sign(candidateLocalCheckpointDomain, raw)
	if err != nil {
		return nil, err
	}
	if err = signing.Verify(card.Key, candidateLocalCheckpointDomain, raw, sig); err != nil {
		return nil, err
	}
	wire, err := artifact.EncodeBounded(candidateLocalCheckpointEnvelope{Body: raw, Signature: sig}, CandidateSignedCheckpointMaxBytes)
	if err != nil {
		return nil, err
	}
	return &CandidateSignedLocalCheckpoint{state: body, wire: wire}, nil
}
func decodeCandidateLocalCheckpoint(wire []byte) (*candidateLocalCheckpointBody, *candidateLocalCheckpointEnvelope, error) {
	var frame candidateLocalCheckpointEnvelope
	if err := artifact.DecodeBounded(wire, &frame, CandidateSignedCheckpointMaxBytes); err != nil {
		return nil, nil, err
	}
	var body candidateLocalCheckpointBody
	if err := artifact.DecodeBounded(frame.Body, &body, CandidateSignedCheckpointMaxBytes); err != nil {
		return nil, nil, err
	}
	if err := validateCandidateLocalCheckpoint(&body); err != nil {
		return nil, nil, err
	}
	return &body, &frame, nil
}
func validateCandidateLocalCheckpoint(body *candidateLocalCheckpointBody) error {
	if body == nil || body.Version != candidateLocalCheckpointVersion || !body.Pin.valid() || body.Pin.LocalGeneration != body.Pin.Value.Sequence+1 ||
		body.OwnObserved != candidateOwnObservedActive || uint64(len(body.Owners)) != body.Pin.Value.Sequence+1 || len(body.Owners) > CandidateBoundedHistoryLimit+1 {
		return artifact.ErrInvalid
	}
	p := &body.Pin.Value
	anchor, snapshot := body.Anchor.locator(), body.Snapshot.locator()
	if !candidateScaleReceiptLocator(&anchor, p.Anchor, CandidateFixtureAnchorControl) || !candidateScaleReceiptLocator(&snapshot, p.Anchor, CandidateFixtureSnapshotRoot) {
		return ErrReference
	}
	seen := make(map[nextwire.RecordRef]bool, len(body.Owners))
	for i := range body.Owners {
		o := &body.Owners[i]
		loc := o.Location.locator()
		if o.Sequence != uint64(i) || seen[loc.Owner] || loc.Owner == (nextwire.RecordRef{}) || !candidateScaleReceiptLocator(&loc, loc.Owner, CandidateFixtureAnchorControl) {
			return ErrReference
		}
		seen[loc.Owner] = true
	}
	if body.Owners[len(body.Owners)-1].Location != body.Anchor {
		return ErrReference
	}
	return nil
}

// VerifyCandidateSignedLocalCheckpoint authenticates both the exact
// canonical envelope and its local observation against the actual expected
// authority card. The source caller must obtain and verify that card in
// the accepted pinned context; this function does not discover it.
// expected may be nil for an intact local file open. Every subsequent read
// independently checks actual current trust, identity and data.
func VerifyCandidateSignedLocalCheckpoint(wire, cardWire []byte, expected *CandidatePinState) (*CandidateSignedLocalCheckpoint, error) {
	body, frame, err := decodeCandidateLocalCheckpoint(wire)
	if err != nil {
		return nil, err
	}
	if expected != nil && (!expected.valid() || body.Pin != *expected) {
		return nil, ErrCandidatePinIdentity
	}
	card, id, err := nextwire.DecodeDeviceCard(cardWire, CandidateSignedCheckpointMaxBytes)
	if err != nil {
		return nil, err
	}
	if id != body.Pin.Value.Device {
		return nil, artifact.ErrAuthority
	}
	if err = signing.Verify(card.Key, candidateLocalCheckpointDomain, frame.Body, frame.Signature); err != nil {
		return nil, err
	}
	return &CandidateSignedLocalCheckpoint{state: body, wire: bytes.Clone(wire)}, nil
}

// CheckCandidateSignedCheckpointCommit verifies that an in-process
// signed checkpoint was prepared from this exact independently checked
// pin receipt and the transaction's derived resulting local state.
// A decoded signed file is a read observation, never commit evidence.
func CheckCandidateSignedCheckpointCommit(c *CandidateSignedLocalCheckpoint, receipt *CandidatePinReceipt, next *CandidatePinState) error {
	if c == nil || !receipt.valid() || !next.valid() || c.prepared != receipt || c.state == nil || c.state.Pin != *next || next.Value != receipt.value {
		return artifact.ErrInvalid
	}
	return nil
}
