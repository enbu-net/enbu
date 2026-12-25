// Package nextwire implements an initial structural codec for spec/next.
// No result authorizes a signer, permits an update, verifies a signature,
// or validates an encrypted pack.
package nextwire

import (
	"crypto/sha512"
	"fmt"

	"github.com/enbu-net/enbu/pkg/artifact"
)

type StatementID artifact.Digest
type ObjectID artifact.Digest
type DeviceID artifact.Digest
type WorkspaceID artifact.ID
type ScopeID artifact.ID

// RecordRef carries both hashes, which differ by design.
type RecordRef struct {
	_         struct{} `cbor:",toarray"`
	Statement StatementID
	Object    ObjectID
}

const (
	version      = 1
	deviceKind   = "enbu.device-card"
	commitKind   = "enbu.commit"
	packKind     = "enbu.pack"
	signingSuite = "enbu.sign.v1"
)

type PublicKeyWire struct {
	_     struct{} `cbor:",toarray"`
	Suite string
	Key   []byte
}

type DeviceCard struct {
	_         struct{} `cbor:",toarray"`
	Kind      string
	Version   uint64
	Key       PublicKeyWire
	Recipient string
}

func (card *DeviceCard) validShape() bool {
	return card != nil && card.Kind == deviceKind && card.Version == version && card.Key.Suite == signingSuite &&
		len(card.Key.Key) != 0 && card.Recipient != ""
}

// EncodeDeviceCard encodes the draft's public card shape, not an authenticated
// identity. Key interpretation and recipient validation are separate.
func EncodeDeviceCard(key []byte, recipient string, limit int) ([]byte, DeviceID, error) {
	card := DeviceCard{Kind: deviceKind, Version: version, Key: PublicKeyWire{Suite: signingSuite, Key: key}, Recipient: recipient}
	if !card.validShape() {
		return nil, DeviceID{}, artifact.ErrInvalid
	}
	wire, err := artifact.EncodeBounded(&card, limit)
	if err != nil {
		return nil, DeviceID{}, err
	}
	return wire, DeviceID(sha512.Sum384(wire)), nil
}

// DecodeDeviceCard checks canonical bytes and the public card shape only.
// A caller must validate actual algorithms and prove key possession.
func DecodeDeviceCard(wire []byte, limit int) (*DeviceCard, DeviceID, error) {
	var card DeviceCard
	if err := artifact.DecodeBounded(wire, &card, limit); err != nil {
		return nil, DeviceID{}, err
	}
	if !card.validShape() {
		return nil, DeviceID{}, artifact.ErrInvalid
	}
	return &card, DeviceID(sha512.Sum384(wire)), nil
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
	return wire, StatementID(sha512.Sum384(wire)), nil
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
	return wire, RecordRef{Statement: StatementID(sha512.Sum384(body)), Object: ObjectID(sha512.Sum384(wire))}, nil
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
			Statement: StatementID(sha512.Sum384(outer.Body)),
			Object:    ObjectID(sha512.Sum384(wire)),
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
	return wire, ObjectID(sha512.Sum384(wire)), nil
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
	return &pack, ObjectID(sha512.Sum384(wire)), nil
}
