package nexttrust

import (
	"bytes"
	"slices"

	"github.com/enbu-net/enbu/pkg/age"
	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
	"github.com/enbu-net/enbu/pkg/secretmem"
	"github.com/enbu-net/enbu/pkg/signing"
)

const (
	CandidateLocalAuthorityMaxBytes     = 2 << 20
	candidateLocalAuthorityDomain       = "enbu.next.local-authority-checkpoint.v1"
	candidateLocalAuthorityVersion      = 1
	candidateLocalAuthorityItems        = 4096
	candidateAuthorityInventoryReady    = 1
	candidateAuthorityInventoryWithheld = 2
)

type candidateLocalAuthorityPublic struct {
	_                          struct{} `cbor:",toarray"`
	Version                    uint64
	Pin                        CandidatePinState
	Anchor, Snapshot, Coverage candidateLocalCheckpointLocator
	Owners                     []candidateLocalCheckpointOwner
	Ciphertext                 []byte
}
type candidateLocalAuthorityFrame struct {
	_               struct{} `cbor:",toarray"`
	Body, Signature []byte
}
type candidateLocalAuthorityHistory struct {
	_          struct{} `cbor:",toarray"`
	ID         nextwire.ObjectID
	Size       int
	Generation uint64
}
type candidateLocalAuthorityPendingRekey struct {
	_       struct{} `cbor:",toarray"`
	Version nextwire.VersionID
	Chunks  []nextwire.ObjectID
}
type candidateLocalAuthorityRekey struct {
	_          struct{} `cbor:",toarray"`
	Total      int
	Pending    []candidateLocalAuthorityPendingRekey
	UsedKeys   [][32]byte
	UsedChunks []nextwire.ObjectID
}
type candidateLocalAuthorityPrivate struct {
	_              struct{} `cbor:",toarray"`
	Version        uint64
	Pin            CandidatePinValue
	InventoryState uint8
	History        []candidateLocalAuthorityHistory
	Retired        []nextwire.DeviceID
	Rekey          *candidateLocalAuthorityRekey
}

// CandidateEncryptedAuthorityCheckpoint is a distinct local experiment's
// signed, own-device age-encrypted authority baseline. Only wire bytes
// are exposed; the own-read local envelope cannot stand in for it.
type CandidateEncryptedAuthorityCheckpoint struct{ wire []byte }

func (c *CandidateEncryptedAuthorityCheckpoint) Wire() ([]byte, error) {
	if c == nil || len(c.wire) == 0 {
		return nil, artifact.ErrInvalid
	}
	return bytes.Clone(c.wire), nil
}

// PrepareCandidateEncryptedAuthorityCheckpoint can only encode an
// independently verified actual matching authority/pin receipt, signed by
// the actual expected authority card and encrypted to its own age
// recipient. It stores no raw key, plaintext member name or secret value.
// It is not yet a product pin/store format or a monotonic counter.
func PrepareCandidateEncryptedAuthorityCheckpoint(pin *CandidatePinState, receipt *CandidatePinReceipt, authority *CandidateScaleAuthorityReceipt, cardWire []byte, signer signing.Signer) (*CandidateEncryptedAuthorityCheckpoint, error) {
	if !pin.valid() || !receipt.valid() || !authority.valid() || signer == nil || pin.Value != receipt.value || pin.Value != authority.proof.value ||
		pin.LocalGeneration != pin.Value.Sequence+1 || receipt.scale != nil && receipt.scale != authority.proof {
		return nil, artifact.ErrInvalid
	}
	p := authority.proof
	if p.pathMode != CandidateFixtureDirectPath {
		return nil, ErrHandoverUnsupported
	}
	if p.retired[p.value.Device] || p.inventory != nil && !p.inventory.hasDevice(p.value.Device) ||
		p.inventory == nil && (p.rekey == nil || len(p.retired) == 0) {
		return nil, artifact.ErrAuthority
	}
	card, device, err := nextwire.DecodeDeviceCard(cardWire, CandidateSignedCheckpointMaxBytes)
	if err != nil {
		return nil, err
	}
	if device != pin.Value.Device || !signer.Public().Equal(card.Key) {
		return nil, artifact.ErrAuthority
	}
	return secretmem.Run(func() (*CandidateEncryptedAuthorityCheckpoint, error) {
		private, err := candidateAuthorityPrivateFromReceipt(p)
		if err != nil {
			return nil, err
		}
		plain, err := artifact.EncodeBounded(private, CandidateLocalAuthorityMaxBytes)
		if err != nil {
			return nil, err
		}
		defer clear(plain)
		encrypted, err := age.EncryptForPublicKeys(plain, []string{card.Recipient})
		if err != nil {
			return nil, err
		}
		body := &candidateLocalAuthorityPublic{Version: candidateLocalAuthorityVersion, Pin: *pin, Anchor: candidateLocalLocator(&p.cut.Anchor), Snapshot: candidateLocalLocator(&p.cut.Snapshot), Coverage: candidateLocalLocator(&p.cut.Coverage), Owners: make([]candidateLocalCheckpointOwner, len(p.owners)), Ciphertext: encrypted}
		for i := range p.owners {
			body.Owners[i] = candidateLocalCheckpointOwner{Sequence: uint64(i), Location: candidateLocalLocator(&p.owners[i])}
		}
		return signCandidateLocalAuthority(body, signer, card)
	})
}
func signCandidateLocalAuthority(body *candidateLocalAuthorityPublic, signer signing.Signer, card *nextwire.DeviceCard) (*CandidateEncryptedAuthorityCheckpoint, error) {
	if err := validateCandidateLocalAuthorityPublic(body); err != nil {
		return nil, err
	}
	raw, err := artifact.EncodeBounded(body, CandidateLocalAuthorityMaxBytes)
	if err != nil {
		return nil, err
	}
	sig, err := signer.Sign(candidateLocalAuthorityDomain, raw)
	if err != nil {
		return nil, err
	}
	if err = signing.Verify(card.Key, candidateLocalAuthorityDomain, raw, sig); err != nil {
		return nil, err
	}
	wire, err := artifact.EncodeBounded(candidateLocalAuthorityFrame{Body: raw, Signature: sig}, CandidateLocalAuthorityMaxBytes)
	if err != nil {
		return nil, err
	}
	return &CandidateEncryptedAuthorityCheckpoint{wire: wire}, nil
}
func validateCandidateLocalAuthorityPublic(body *candidateLocalAuthorityPublic) error {
	if body == nil || body.Version != candidateLocalAuthorityVersion || len(body.Ciphertext) == 0 || len(body.Ciphertext) > CandidateLocalAuthorityMaxBytes {
		return artifact.ErrInvalid
	}
	// Reuse only the structural exact pin/owner shape, not an own-read
	// observation or any authority assertion from another domain.
	shape := &candidateLocalCheckpointBody{Version: candidateLocalCheckpointVersion, Pin: body.Pin, OwnObserved: candidateOwnObservedActive, Anchor: body.Anchor, Snapshot: body.Snapshot, Owners: body.Owners}
	if err := validateCandidateLocalCheckpoint(shape); err != nil {
		return err
	}
	cov := body.Coverage.locator()
	if !candidateScaleReceiptLocator(&cov, body.Pin.Value.Anchor, CandidateFixtureCoverageRoot) {
		return ErrReference
	}
	return nil
}
func decodeCandidateLocalAuthority(wire []byte) (*candidateLocalAuthorityPublic, *candidateLocalAuthorityFrame, error) {
	var frame candidateLocalAuthorityFrame
	if err := artifact.DecodeBounded(wire, &frame, CandidateLocalAuthorityMaxBytes); err != nil {
		return nil, nil, err
	}
	var public candidateLocalAuthorityPublic
	if err := artifact.DecodeBounded(frame.Body, &public, CandidateLocalAuthorityMaxBytes); err != nil {
		return nil, nil, err
	}
	if err := validateCandidateLocalAuthorityPublic(&public); err != nil {
		return nil, nil, err
	}
	return &public, &frame, nil
}

func candidateAuthorityPrivateFromReceipt(p *candidateScaleAuthorityReceipt) (*candidateLocalAuthorityPrivate, error) {
	out := &candidateLocalAuthorityPrivate{Version: candidateLocalAuthorityVersion, Pin: p.value, InventoryState: candidateAuthorityInventoryReady, History: make([]candidateLocalAuthorityHistory, len(p.history)), Retired: make([]nextwire.DeviceID, 0, len(p.retired))}
	if p.inventory == nil {
		out.InventoryState = candidateAuthorityInventoryWithheld
	}
	for i, h := range p.history {
		out.History[i] = candidateLocalAuthorityHistory{ID: h.id, Size: h.size, Generation: h.generation}
	}
	for id, retired := range p.retired {
		if !retired {
			return nil, artifact.ErrInvalid
		}
		out.Retired = append(out.Retired, id)
	}
	sortAuthorityIDs(out.Retired)
	if p.rekey != nil {
		r, err := candidateAuthorityPrivateRekey(p.rekey)
		if err != nil {
			return nil, err
		}
		out.Rekey = r
	}
	if _, err := validateCandidateAuthorityPrivate(out, &p.value, p.verified[p.value.Anchor].body.Keys.Generation); err != nil {
		return nil, err
	}
	return out, nil
}
func candidateAuthorityPrivateRekey(s *candidateMembershipRekeyState) (*candidateLocalAuthorityRekey, error) {
	if s == nil {
		return nil, artifact.ErrInvalid
	}
	if len(s.usedKeys) > candidateLocalAuthorityItems || len(s.usedChunks) > candidateLocalAuthorityItems {
		return nil, nextwire.ErrPayloadBudget
	}
	out := &candidateLocalAuthorityRekey{Total: s.total, Pending: make([]candidateLocalAuthorityPendingRekey, len(s.remaining)), UsedKeys: make([][32]byte, 0, len(s.usedKeys)), UsedChunks: make([]nextwire.ObjectID, 0, len(s.usedChunks))}
	for i, p := range s.remaining {
		out.Pending[i] = candidateLocalAuthorityPendingRekey{Version: p.version, Chunks: slices.Clone(p.chunks)}
	}
	for id, used := range s.usedKeys {
		if !used {
			return nil, artifact.ErrInvalid
		}
		out.UsedKeys = append(out.UsedKeys, id)
	}
	for id, used := range s.usedChunks {
		if !used {
			return nil, artifact.ErrInvalid
		}
		out.UsedChunks = append(out.UsedChunks, id)
	}
	sortAuthorityIDs(out.UsedKeys)
	sortAuthorityIDs(out.UsedChunks)
	return out, nil
}
func sortAuthorityIDs[T ~[32]byte](ids []T) {
	slices.SortFunc(ids, func(a, b T) int { return bytes.Compare(a[:], b[:]) })
}
func strictAuthorityIDs[T ~[32]byte](ids []T) bool {
	var zero T
	for i, id := range ids {
		if id == zero || i > 0 && bytes.Compare(ids[i-1][:], id[:]) >= 0 {
			return false
		}
	}
	return true
}
