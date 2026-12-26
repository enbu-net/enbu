package nexttrust

import (
	"bytes"
	"context"

	"github.com/enbu-net/enbu/pkg/age"
	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
	"github.com/enbu-net/enbu/pkg/secretmem"
	"github.com/enbu-net/enbu/pkg/signing"
)

const candidateRoutedAuthorityVersion = 2
const candidateRoutedAuthorityDomain = "enbu.next.local-authority-checkpoint.v2"
const candidateRoutedOutboxVersion = 3
const candidateRoutedOutboxDomain = "enbu.next.local-authority-checkpoint.v3"

// Version 3 signs the exact staged wrapper digest alongside the
// complete v2 public body. Private plaintext and encryption are
// unchanged, and there is no second signature.
// CandidateLocalDigest is only a local checkpoint/outbox SHA-384 checksum.
// It is not a protocol object, statement, device or material digest.
type CandidateLocalDigest [48]byte

type candidateRoutedOutboxBody struct {
	_            struct{} `cbor:",toarray"`
	Version      uint64
	Body         candidateLocalAuthorityPublic
	OutboxDigest CandidateLocalDigest
}
type candidateRoutedAuthorityDecoded struct {
	public *candidateLocalAuthorityPublic
	frame  *candidateLocalAuthorityFrame
	domain string
	digest CandidateLocalDigest
}

type candidateRoutedAuthorityPrivate struct {
	_        struct{} `cbor:",toarray"`
	Version  uint64
	Baseline candidateLocalAuthorityPrivate
	Routes   candidateLocalAuthorityRoutes
}

// CandidateRoutedAuthorityCheckpoint is an authenticated local
// observation. Only an in-process prepared object has exact receipt
// provenance for a CAS commit. Restoring decrypted authority is a
// separate actual remote verification operation.
type CandidateRoutedAuthorityCheckpoint struct {
	pin          CandidatePinState
	wire         []byte
	prepared     *CandidatePinReceipt
	outboxDigest CandidateLocalDigest
}

func (c *CandidateRoutedAuthorityCheckpoint) Wire() ([]byte, error) {
	if c == nil || len(c.wire) == 0 || !c.pin.valid() {
		return nil, artifact.ErrInvalid
	}
	return bytes.Clone(c.wire), nil
}
func (c *CandidateRoutedAuthorityCheckpoint) State() (CandidatePinState, error) {
	if c == nil || len(c.wire) == 0 || !c.pin.valid() {
		return CandidatePinState{}, artifact.ErrInvalid
	}
	return c.pin, nil
}

// OutboxDigest is authenticated only when the checkpoint is a valid
// verified/prepared v3 observation. It is not a publication receipt.
func (c *CandidateRoutedAuthorityCheckpoint) OutboxDigest() (CandidateLocalDigest, bool) {
	if c == nil || len(c.wire) == 0 || !c.pin.valid() || c.outboxDigest == (CandidateLocalDigest{}) {
		return CandidateLocalDigest{}, false
	}
	return c.outboxDigest, true
}

func PrepareCandidateRoutedAuthorityCheckpoint(ctx context.Context, pin *CandidatePinState, receipt *CandidatePinReceipt, authority *CandidateScaleAuthorityReceipt, source *CandidateDeltaFixtureReader, access *CandidatePinnedCheckpointAccess, cardWire []byte, signer signing.Signer) (*CandidateRoutedAuthorityCheckpoint, error) {
	return prepareCandidateRoutedAuthorityCheckpoint(ctx, pin, receipt, authority, source, access, cardWire, signer, nil, CandidateLocalDigest{})
}

// PrepareCandidateRoutedAuthorityCheckpointForOutbox is the explicit
// separate actual receipt preparation for a staged wrapper. The store
// must independently require this exact digest before completion.
func PrepareCandidateRoutedAuthorityCheckpointForOutbox(ctx context.Context, pin *CandidatePinState, receipt *CandidatePinReceipt, authority *CandidateScaleAuthorityReceipt, source *CandidateDeltaFixtureReader, access *CandidatePinnedCheckpointAccess, cardWire []byte, signer signing.Signer, digest CandidateLocalDigest) (*CandidateRoutedAuthorityCheckpoint, error) {
	if digest == (CandidateLocalDigest{}) {
		return nil, artifact.ErrInvalid
	}
	return prepareCandidateRoutedAuthorityCheckpoint(ctx, pin, receipt, authority, source, access, cardWire, signer, nil, digest)
}
func prepareCandidateRoutedAuthorityCheckpoint(ctx context.Context, pin *CandidatePinState, receipt *CandidatePinReceipt, authority *CandidateScaleAuthorityReceipt, source *CandidateDeltaFixtureReader, access *CandidatePinnedCheckpointAccess, cardWire []byte, signer signing.Signer, session *candidateOCIReadSession, digest CandidateLocalDigest) (*CandidateRoutedAuthorityCheckpoint, error) {
	if source == nil || source.source == nil || signer == nil || !routedCheckpointReceiptMatches(pin, receipt, authority, digest) {
		return nil, artifact.ErrInvalid
	}
	p := authority.proof
	if p.pathMode != CandidateFixtureDirectPath {
		return nil, ErrHandoverUnsupported
	}
	if p.retired[p.value.Device] || p.inventory != nil && !p.inventory.hasDevice(p.value.Device) || p.inventory == nil && (p.rekey == nil || len(p.retired) == 0) {
		return nil, artifact.ErrAuthority
	}
	card, device, err := nextwire.DecodeDeviceCard(cardWire, CandidateSignedCheckpointMaxBytes)
	if err != nil {
		return nil, err
	}
	if device != pin.Value.Device || !signer.Public().Equal(card.Key) {
		return nil, artifact.ErrAuthority
	}
	return secretmem.Run(func() (*CandidateRoutedAuthorityCheckpoint, error) {
		baseline, err := candidateAuthorityPrivateFromReceipt(p)
		if err != nil {
			return nil, err
		}
		body := &candidateLocalAuthorityPublic{Version: candidateRoutedAuthorityVersion, Pin: *pin, Anchor: candidateLocalLocator(&p.cut.Anchor), Snapshot: candidateLocalLocator(&p.cut.Snapshot), Coverage: candidateLocalLocator(&p.cut.Coverage), Owners: make([]candidateLocalCheckpointOwner, len(p.owners))}
		for i := range p.owners {
			body.Owners[i] = candidateLocalCheckpointOwner{Sequence: uint64(i), Location: candidateLocalLocator(&p.owners[i])}
		}
		routes, err := buildCandidateLocalAuthorityRoutes(ctx, source, access, body, p, session)
		if err != nil {
			return nil, err
		}
		private := &candidateRoutedAuthorityPrivate{Version: candidateRoutedAuthorityVersion, Baseline: *baseline, Routes: *routes}
		plain, err := artifact.EncodeBounded(private, CandidateLocalAuthorityMaxBytes)
		if err != nil {
			return nil, err
		}
		defer clear(plain)
		body.Ciphertext, err = age.EncryptForPublicKeys(plain, []string{card.Recipient})
		if err != nil {
			return nil, err
		}
		wire, err := signCandidateRoutedAuthority(body, signer, card, digest)
		if err != nil {
			return nil, err
		}
		return &CandidateRoutedAuthorityCheckpoint{pin: *pin, wire: wire, prepared: receipt, outboxDigest: digest}, nil
	})
}
func routedCheckpointReceiptMatches(pin *CandidatePinState, receipt *CandidatePinReceipt, authority *CandidateScaleAuthorityReceipt, digest CandidateLocalDigest) bool {
	return pin.valid() && receipt.valid() && authority.valid() &&
		pin.Value == receipt.value && pin.Value == authority.proof.value &&
		pin.LocalGeneration == pin.Value.Sequence+1 &&
		(digest == (CandidateLocalDigest{}) || pin.Value.Sequence != 0) &&
		(receipt.scale == nil || receipt.scale == authority.proof)
}

func validateCandidateRoutedAuthorityPublic(body *candidateLocalAuthorityPublic) error {
	if body == nil || body.Version != candidateRoutedAuthorityVersion {
		return artifact.ErrInvalid
	}
	shape := *body
	shape.Version = candidateLocalAuthorityVersion
	return validateCandidateLocalAuthorityPublic(&shape)
}
func signCandidateRoutedAuthority(body *candidateLocalAuthorityPublic, signer signing.Signer, card *nextwire.DeviceCard, digest CandidateLocalDigest) ([]byte, error) {
	if err := validateCandidateRoutedAuthorityPublic(body); err != nil {
		return nil, err
	}
	var value any = body
	domain := candidateRoutedAuthorityDomain
	if digest != (CandidateLocalDigest{}) {
		if body.Pin.Value.Sequence == 0 {
			return nil, artifact.ErrInvalid
		}
		value = &candidateRoutedOutboxBody{Version: candidateRoutedOutboxVersion, Body: *body, OutboxDigest: digest}
		domain = candidateRoutedOutboxDomain
	}
	raw, err := artifact.EncodeBounded(value, CandidateLocalAuthorityMaxBytes)
	if err != nil {
		return nil, err
	}
	sig, err := signer.Sign(domain, raw)
	if err != nil {
		return nil, err
	}
	if err = signing.Verify(card.Key, domain, raw, sig); err != nil {
		return nil, err
	}
	return artifact.EncodeBounded(candidateLocalAuthorityFrame{Body: raw, Signature: sig}, CandidateLocalAuthorityMaxBytes)
}
func decodeCandidateRoutedAuthority(wire []byte) (*candidateRoutedAuthorityDecoded, error) {
	var frame candidateLocalAuthorityFrame
	if err := artifact.DecodeBounded(wire, &frame, CandidateLocalAuthorityMaxBytes); err != nil {
		return nil, err
	}
	var body candidateLocalAuthorityPublic
	if err := artifact.DecodeBounded(frame.Body, &body, CandidateLocalAuthorityMaxBytes); err == nil {
		if e := validateCandidateRoutedAuthorityPublic(&body); e != nil {
			return nil, e
		}
		return &candidateRoutedAuthorityDecoded{public: &body, frame: &frame, domain: candidateRoutedAuthorityDomain}, nil
	}
	var bound candidateRoutedOutboxBody
	if err := artifact.DecodeBounded(frame.Body, &bound, CandidateLocalAuthorityMaxBytes); err != nil {
		return nil, err
	}
	if bound.Version != candidateRoutedOutboxVersion || bound.OutboxDigest == (CandidateLocalDigest{}) || bound.Body.Pin.Value.Sequence == 0 {
		return nil, artifact.ErrInvalid
	}
	if err := validateCandidateRoutedAuthorityPublic(&bound.Body); err != nil {
		return nil, err
	}
	return &candidateRoutedAuthorityDecoded{public: &bound.Body, frame: &frame, domain: candidateRoutedOutboxDomain, digest: bound.OutboxDigest}, nil
}

// Verify authenticates the local signed observation against an actual
// independently established card. No authority or monotonicity is
// inferred from this encrypted byte envelope.
func VerifyCandidateRoutedAuthorityCheckpoint(wire, cardWire []byte, expected *CandidatePinState) (*CandidateRoutedAuthorityCheckpoint, error) {
	decoded, err := decodeCandidateRoutedAuthority(wire)
	if err != nil {
		return nil, err
	}
	if err = verifyCandidateRoutedAuthorityFrame(decoded, cardWire, expected); err != nil {
		return nil, err
	}
	return &CandidateRoutedAuthorityCheckpoint{pin: decoded.public.Pin, wire: bytes.Clone(wire), outboxDigest: decoded.digest}, nil
}
func verifyCandidateRoutedAuthorityFrame(decoded *candidateRoutedAuthorityDecoded, cardWire []byte, expected *CandidatePinState) error {
	body := decoded.public
	if expected != nil && (!expected.valid() || *expected != body.Pin) {
		return ErrCandidatePinIdentity
	}
	card, device, err := nextwire.DecodeDeviceCard(cardWire, CandidateSignedCheckpointMaxBytes)
	if err != nil {
		return err
	}
	if device != body.Pin.Value.Device {
		return artifact.ErrAuthority
	}
	return signing.Verify(card.Key, decoded.domain, decoded.frame.Body, decoded.frame.Signature)
}
func CheckCandidateRoutedAuthorityCheckpointCommit(c *CandidateRoutedAuthorityCheckpoint, receipt *CandidatePinReceipt, next *CandidatePinState) error {
	if c == nil || !receipt.valid() || !next.valid() || c.prepared != receipt || c.pin != *next || next.Value != receipt.value {
		return artifact.ErrInvalid
	}
	return nil
}

// CandidateRoutedAuthorityReopen contains only the independently
// reconstructed actual receipt and the verified local route resolver.
// It is not a remote-discovery implementation or newest-head proof.
type CandidateRoutedAuthorityReopen struct {
	Authority *CandidateScaleAuthorityReceipt
	Reader    *CandidateDeltaFixtureReader
	proof     *candidateScaleAuthorityReceipt
	source    *CandidateDeltaFixtureReader
}

// A fresh process needs only the actual pinned local card, intact pin,
// actual access identity/root/grant and untrusted transport; no prior
// recipe or raw route map. All selected bytes are revalidated.
func RestoreCandidateRoutedAuthorityCheckpoint(ctx context.Context, transport CandidateOCITransport, access *CandidatePinnedCheckpointAccess, expected *CandidatePinState, cardWire, wire []byte, oci CandidateOCIBudget, b CandidateFixtureBudget) (*CandidateRoutedAuthorityReopen, error) {
	if transport == nil || access == nil || access.Identity == nil || !expected.valid() {
		return nil, artifact.ErrInvalid
	}
	decoded, err := decodeCandidateRoutedAuthority(wire)
	if err != nil {
		return nil, err
	}
	public := decoded.public
	if public.Pin != *expected || access.Genesis != expected.Value.Root || access.Device != expected.Value.Device {
		return nil, ErrCandidatePinIdentity
	}
	if err = verifyCandidateRoutedAuthorityFrame(decoded, cardWire, expected); err != nil {
		return nil, err
	}
	return secretmem.Run(func() (*CandidateRoutedAuthorityReopen, error) {
		plain, err := age.Decrypt(public.Ciphertext, access.Identity)
		if err != nil {
			return nil, err
		}
		defer clear(plain)
		var payload candidateRoutedAuthorityPrivate
		if err = artifact.DecodeBounded(plain, &payload, CandidateLocalAuthorityMaxBytes); err != nil {
			return nil, err
		}
		if payload.Version != candidateRoutedAuthorityVersion {
			return nil, artifact.ErrInvalid
		}
		source, err := openCandidateLocalAuthorityRoutes(transport, access, public, &payload.Routes, oci)
		if err != nil {
			return nil, err
		}
		return verifyCandidateRoutedAuthorityData(ctx, source, access, decoded, &payload.Baseline, cardWire, b)
	})
}
func verifyCandidateRoutedAuthorityData(ctx context.Context, source *CandidateDeltaFixtureReader, access *CandidatePinnedCheckpointAccess, decoded *candidateRoutedAuthorityDecoded, payload *candidateLocalAuthorityPrivate, cardWire []byte, b CandidateFixtureBudget) (*CandidateRoutedAuthorityReopen, error) {
	public := decoded.public
	base, err := source.source.candidateOperation()
	if err != nil {
		return nil, err
	}
	in := &CandidateFixtureInput{Genesis: access.Genesis, Root: access.Root, Grant: access.Grant, Anchor: public.Anchor.locator(), Snapshot: public.Snapshot.locator(), Device: access.Device, Identity: access.Identity}
	trust, err := checkCandidatePublicTrustAtSequence(ctx, base, in, public.Pin.Value.Sequence, b)
	if err != nil {
		return nil, err
	}
	if !bytes.Equal(cardWire, trust.cardWire) {
		return nil, artifact.ErrAuthority
	}
	if err = verifyCandidateLocalAuthorityCardDomain(ctx, base, trust, access, &public.Pin.Value, decoded.frame, b, decoded.domain); err != nil {
		return nil, err
	}
	state, ready, err := candidateLocalAuthorityStateFromPrivate(public, payload, trust)
	if err != nil {
		return nil, err
	}
	if err = readCandidateLocalAuthorityChain(ctx, base, trust, public, state, b.MaxRecordBytes); err != nil {
		return nil, err
	}
	session, ok := base.(*candidateOCIReadSession)
	if !ok {
		return nil, artifact.ErrInvalid
	}
	if err = checkCandidateRoutedOwnerDescriptors(source, session.manifests); err != nil {
		return nil, err
	}
	if err = restoreCandidateLocalAuthorityData(ctx, source, trust, access, state, ready, b); err != nil {
		return nil, err
	}
	return &CandidateRoutedAuthorityReopen{Authority: &CandidateScaleAuthorityReceipt{proof: state}, Reader: source, proof: state, source: source}, nil
}
