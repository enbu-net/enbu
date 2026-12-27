package nextwire

import (
	"bytes"
	"crypto/sha256"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/signing"
	"github.com/fxamacker/cbor/v2"
)

const rootKind = "enbu.root"

// RootSigner distinguishes the CDDL's two- and three-field variants.
// Scopes is nil, meaning every scope, or a list for a recovery signer.
// An ordinary device signer has no third field.
type RootSigner struct {
	Card     DeviceCard
	Recovery bool
	Scopes   []ScopeID
}

type deviceSignerWire struct {
	_        struct{} `cbor:",toarray"`
	Card     DeviceCard
	Recovery bool
}

type recoverySignerWire struct {
	_        struct{} `cbor:",toarray"`
	Card     DeviceCard
	Recovery bool
	Scopes   []ScopeID
}

type RecoveryProgress struct {
	_      struct{} `cbor:",toarray"`
	OldKey DeviceID
	Scopes []ScopeID
}

// Root is the structure of a Root statement, without signature/chain trust.
type Root struct {
	Number    uint64
	Workspace *WorkspaceID
	Previous  *RecordRef
	Threshold uint64
	Signers   []RootSigner
	Directory ScopeID
	Recovery  *RecoveryProgress
	Grants    []RecordRef
}

type rootWire struct {
	_         struct{} `cbor:",toarray"`
	Kind      string
	Version   uint64
	Number    uint64
	Workspace *WorkspaceID
	Previous  *RecordRef
	Threshold uint64
	Signers   []cbor.RawMessage
	Directory ScopeID
	Recovery  *RecoveryProgress
	Grants    []RecordRef
}

func (r *Root) validShape() bool {
	genesis := r.Number == 0
	if genesis != (r.Workspace == nil) || genesis != (r.Previous == nil) ||
		r.Grants == nil || genesis && len(r.Grants) != 0 ||
		r.Threshold == 0 || len(r.Signers) == 0 {
		return false
	}
	if r.Recovery != nil && (r.Recovery.Scopes == nil || !sortedScopes(r.Recovery.Scopes)) {
		return false
	}
	// Card IDs bind the recipient too. Threshold independence must instead
	// use the normalized signing-key identity, even across recovery roles.
	seen := make(map[signing.DeviceID]bool, len(r.Signers))
	var devices uint64
	for i := range r.Signers {
		s := &r.Signers[i]
		if s.Card.validate() != nil || !s.Recovery && s.Scopes != nil {
			return false
		}
		id := s.Card.Key.DeviceID()
		if seen[id] {
			return false
		}
		seen[id] = true
		if !s.Recovery {
			devices++
		}
	}
	return r.Threshold <= devices
}

// sortedScopes also refuses a repeated scope, so a set has one encoding.
func sortedScopes(scopes []ScopeID) bool {
	for i := 1; i < len(scopes); i++ {
		if bytes.Compare(scopes[i-1][:], scopes[i][:]) >= 0 {
			return false
		}
	}
	return true
}

func encodeRootSigner(s *RootSigner, limit int) ([]byte, error) {
	if s.Recovery {
		return artifact.EncodeBounded(&recoverySignerWire{Card: s.Card, Recovery: true, Scopes: s.Scopes}, limit)
	}
	return artifact.EncodeBounded(&deviceSignerWire{Card: s.Card}, limit)
}

func decodeRootSigner(wire []byte, limit int) (RootSigner, error) {
	// The raw nested union must itself be decoded and re-encoded. Canonical
	// outer CBOR alone does not canonicalize a RawMessage's inner bytes.
	var device deviceSignerWire
	if err := artifact.DecodeBounded(wire, &device, limit); err == nil && !device.Recovery {
		return RootSigner{Card: device.Card}, nil
	}
	var recovery recoverySignerWire
	if err := artifact.DecodeBounded(wire, &recovery, limit); err == nil && recovery.Recovery {
		return RootSigner{Card: recovery.Card, Recovery: true, Scopes: recovery.Scopes}, nil
	}
	return RootSigner{}, artifact.ErrInvalid
}

// EncodeRootBody emits a structurally valid, unsigned statement. It does
// not compute a threshold signature or accept a successor Root.
func EncodeRootBody(root *Root, limit int) ([]byte, StatementID, error) {
	if root == nil || !root.validShape() {
		return nil, StatementID{}, artifact.ErrInvalid
	}
	shape := rootWire{
		Kind: rootKind, Version: version, Number: root.Number, Workspace: root.Workspace,
		Previous: root.Previous, Threshold: root.Threshold,
		Signers: make([]cbor.RawMessage, len(root.Signers)), Directory: root.Directory,
		Recovery: root.Recovery, Grants: root.Grants,
	}
	for i := range root.Signers {
		wire, err := encodeRootSigner(&root.Signers[i], limit)
		if err != nil {
			return nil, StatementID{}, err
		}
		shape.Signers[i] = wire
	}
	wire, err := artifact.EncodeBounded(&shape, limit)
	if err != nil {
		return nil, StatementID{}, err
	}
	return wire, StatementID(sha256.Sum256(wire)), nil
}

// DecodeRootBody validates the statement's deterministic shape and local
// threshold/card-count constraints; it does not verify a Root chain.
func DecodeRootBody(wire []byte, limit int) (*Root, StatementID, error) {
	var shape rootWire
	if err := artifact.DecodeBounded(wire, &shape, limit); err != nil {
		return nil, StatementID{}, err
	}
	if shape.Kind != rootKind || shape.Version != version {
		return nil, StatementID{}, artifact.ErrInvalid
	}
	root := Root{
		Number: shape.Number, Workspace: shape.Workspace, Previous: shape.Previous,
		Threshold: shape.Threshold, Signers: make([]RootSigner, len(shape.Signers)),
		Directory: shape.Directory, Recovery: shape.Recovery, Grants: shape.Grants,
	}
	for i := range shape.Signers {
		s, err := decodeRootSigner(shape.Signers[i], limit)
		if err != nil {
			return nil, StatementID{}, err
		}
		root.Signers[i] = s
	}
	if !root.validShape() {
		return nil, StatementID{}, artifact.ErrInvalid
	}
	return &root, StatementID(sha256.Sum256(wire)), nil
}
