// Package nextwire implements an initial structural codec for spec/next.
// No result authorizes a signer, permits an update, or validates an encrypted
// pack. VerifyStatementSignature checks cryptographic identity only.
package nextwire

import (
	"crypto/sha256"
	"fmt"

	"github.com/enbu-net/enbu/pkg/age"
	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/signing"
)

// Digest is the normative SHA-256 digest of a next-protocol object or plaintext.
// It is deliberately independent of the existing artifact package SHA-384 wire.
type Digest [sha256.Size]byte

type StatementID Digest
type ObjectID Digest
type DeviceID Digest
type WorkspaceID artifact.ID
type ScopeID artifact.ID

// RecordRef carries both hashes, which differ by design.
type RecordRef struct {
	_         struct{} `cbor:",toarray"`
	Statement StatementID
	Object    ObjectID
}

const (
	version    = 1
	deviceKind = "enbu.device-card"
	commitKind = "enbu.commit"
	packKind   = "enbu.pack"
)

type DeviceCard struct {
	_         struct{} `cbor:",toarray"`
	Kind      string
	Version   uint64
	Key       signing.PublicKey
	Recipient string
}

func (card *DeviceCard) validate() error {
	if card == nil || card.Kind != deviceKind || card.Version != version {
		return artifact.ErrInvalid
	}
	if err := card.Key.Validate(); err != nil {
		return err
	}
	if _, err := age.ParseRecipient(card.Recipient); err != nil {
		return err
	}
	return nil
}

func cardWire(card *DeviceCard, limit int) ([]byte, DeviceID, error) {
	if err := card.validate(); err != nil {
		return nil, DeviceID{}, err
	}
	wire, err := artifact.EncodeBounded(card, limit)
	if err != nil {
		return nil, DeviceID{}, err
	}
	return wire, DeviceID(sha256.Sum256(wire)), nil
}

// EncodeDeviceCard returns a canonical public card with validated key
// formats. It does not prove key ownership or grant any permissions.
func EncodeDeviceCard(key signing.PublicKey, recipient string, limit int) ([]byte, DeviceID, error) {
	card := DeviceCard{Kind: deviceKind, Version: version, Key: key, Recipient: recipient}
	return cardWire(&card, limit)
}

// DecodeDeviceCard checks canonical bytes and supported public key formats.
// The caller must still prove key possession and verify authorization.
func DecodeDeviceCard(wire []byte, limit int) (*DeviceCard, DeviceID, error) {
	var card DeviceCard
	if err := artifact.DecodeBounded(wire, &card, limit); err != nil {
		return nil, DeviceID{}, err
	}
	if err := card.validate(); err != nil {
		return nil, DeviceID{}, err
	}
	return &card, DeviceID(sha256.Sum256(wire)), nil
}

type Signature struct {
	_      struct{} `cbor:",toarray"`
	Signer DeviceID
	Value  []byte
}

type signedRecord struct {
	_          struct{} `cbor:",toarray"`
	Body       []byte
	Signatures []Signature
}

type Commit struct {
	_         struct{} `cbor:",toarray"`
	Kind      string
	Version   uint64
	Workspace WorkspaceID
	Scope     ScopeID
	Anchor    RecordRef
	Author    DeviceID
	Changes   ObjectID
}

// UnverifiedCommit is intentionally not a verified authorization or signature.
type UnverifiedCommit struct {
	Ref       RecordRef
	Commit    Commit
	Body      []byte
	Signature Signature
}

// EncodeCommitBody returns the canonical statement to be signed later. It
// intentionally does not choose the still-unresolved signing transcript.
func EncodeCommitBody(workspace WorkspaceID, scope ScopeID, anchor RecordRef, author DeviceID, changes ObjectID, limit int) ([]byte, StatementID, error) {
	body := Commit{Kind: commitKind, Version: version, Workspace: workspace, Scope: scope, Anchor: anchor, Author: author, Changes: changes}
	wire, err := artifact.EncodeBounded(&body, limit)
	if err != nil {
		return nil, StatementID{}, err
	}
	return wire, StatementID(sha256.Sum256(wire)), nil
}

func decodeCommitBody(wire []byte, limit int) (*Commit, error) {
	var body Commit
	if err := artifact.DecodeBounded(wire, &body, limit); err != nil {
		return nil, err
	}
	if body.Kind != commitKind || body.Version != version {
		return nil, artifact.ErrInvalid
	}
	return &body, nil
}

func (body *Commit) signatureShape(sig Signature) bool {
	return sig.Signer == body.Author && len(sig.Value) != 0
}

// EncodeCommitEnvelope takes an existing, opaque signature. It checks the
// shape and author field but does not create or verify a signature.
func EncodeCommitEnvelope(body []byte, sig Signature, limit int) ([]byte, RecordRef, error) {
	commit, err := decodeCommitBody(body, limit)
	if err != nil {
		return nil, RecordRef{}, err
	}
	if !commit.signatureShape(sig) {
		return nil, RecordRef{}, artifact.ErrInvalid
	}
	wire, err := artifact.EncodeBounded(&signedRecord{Body: body, Signatures: []Signature{sig}}, limit)
	if err != nil {
		return nil, RecordRef{}, err
	}
	return wire, RecordRef{Statement: StatementID(sha256.Sum256(body)), Object: ObjectID(sha256.Sum256(wire))}, nil
}

// DecodeCommit checks the structural record only. Its result is unverified,
// even when the signature's stated signer equals the author.
func DecodeCommit(wire []byte, limit int) (*UnverifiedCommit, error) {
	var outer signedRecord
	if err := artifact.DecodeBounded(wire, &outer, limit); err != nil {
		return nil, err
	}
	body, err := decodeCommitBody(outer.Body, limit)
	if err != nil {
		return nil, err
	}
	if len(outer.Signatures) != 1 || !body.signatureShape(outer.Signatures[0]) {
		return nil, artifact.ErrInvalid
	}
	return &UnverifiedCommit{
		Ref: RecordRef{
			Statement: StatementID(sha256.Sum256(outer.Body)),
			Object:    ObjectID(sha256.Sum256(wire)),
		},
		Commit: *body, Body: outer.Body, Signature: outer.Signatures[0],
	}, nil
}

type ContentKind string

const (
	Snapshot     ContentKind = "snapshot"
	Coverage     ContentKind = "coverage"
	Deletions    ContentKind = "deletions"
	Changes      ContentKind = "changes"
	Material     ContentKind = "material"
	HistoryIndex ContentKind = "history-index"
	HistoryPage  ContentKind = "history-page"
	RosterIndex  ContentKind = "roster-index"
	RosterPage   ContentKind = "roster-page"
	SeatIndex    ContentKind = "seat-index"
	SeatPage     ContentKind = "seat-page"
	TreeRoot     ContentKind = "tree-root"
	TreeNode     ContentKind = "tree-node"
	TreeLeaf     ContentKind = "tree-leaf"
	PathIndex    ContentKind = "path-index"
	PathPage     ContentKind = "path-page"
)

type Pack struct {
	_         struct{} `cbor:",toarray"`
	Kind      string
	Version   uint64
	Workspace WorkspaceID
	Scope     ScopeID
	Content   ContentKind
	Payload   []byte
}

func (k ContentKind) valid() bool {
	switch k {
	case Snapshot, Coverage, Deletions, Changes, Material, HistoryIndex, HistoryPage,
		RosterIndex, RosterPage, SeatIndex, SeatPage, TreeRoot, TreeNode, TreeLeaf,
		PathIndex, PathPage:
		return true
	default:
		return false
	}
}

// Encrypted identifies the normative symmetric-AEAD payload kinds.
// Key-tree/seat/path payloads are plaintext and must use the plain codec.
func (k ContentKind) Encrypted() bool {
	switch k {
	case Snapshot, Coverage, Deletions, Changes, Material, HistoryIndex, HistoryPage, RosterIndex, RosterPage:
		return true
	default:
		return false
	}
}

// EncodePack encodes the outer pack header with opaque payload bytes. The
// caller must choose a format-specific budget and verify the payload later.
func EncodePack(workspace WorkspaceID, scope ScopeID, kind ContentKind, payload []byte, limit int) ([]byte, ObjectID, error) {
	if !kind.valid() || payload == nil {
		return nil, ObjectID{}, artifact.ErrInvalid
	}
	pack := Pack{Kind: packKind, Version: version, Workspace: workspace, Scope: scope, Content: kind, Payload: payload}
	wire, err := artifact.EncodeBounded(&pack, limit)
	if err != nil {
		return nil, ObjectID{}, err
	}
	return wire, ObjectID(sha256.Sum256(wire)), nil
}

// DecodePack checks the outer wire, not the payload's confidentiality,
// authorization, schema, or relation to a signed record.
func DecodePack(wire []byte, limit int) (*Pack, ObjectID, error) {
	var pack Pack
	if err := artifact.DecodeBounded(wire, &pack, limit); err != nil {
		return nil, ObjectID{}, err
	}
	if pack.Kind != packKind || pack.Version != version || !pack.Content.valid() || pack.Payload == nil {
		return nil, ObjectID{}, fmt.Errorf("%w: invalid pack", artifact.ErrInvalid)
	}
	return &pack, ObjectID(sha256.Sum256(wire)), nil
}
