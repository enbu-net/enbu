package nextwire

import (
	"crypto/sha512"
	"math/bits"

	"github.com/enbu-net/enbu/pkg/artifact"
)

const (
	grantKind  = "enbu.grant"
	anchorKind = "enbu.anchor"
)

// MembershipDigest and SnapshotDigest are not content-addressed record IDs.
type MembershipDigest artifact.Digest
type SnapshotDigest artifact.Digest

// Grant is an unsigned statement; no Root or Authority has been verified.
type Grant struct {
	_          struct{} `cbor:",toarray"`
	Kind       string
	Version    uint64
	Workspace  WorkspaceID
	Scope      ScopeID
	Root       RecordRef
	Previous   *RecordRef
	Term       uint64
	Authority  DeviceID
	Base       *RecordRef
	Membership *MembershipDigest
}

func (g *Grant) validShape() bool {
	// CDDL: a normal handover has a base; null base is emergency and
	// carries a membership commitment instead.
	return g.Kind == grantKind && g.Version == version && (g.Base == nil) == (g.Membership != nil)
}

func EncodeGrantBody(g *Grant, limit int) ([]byte, StatementID, error) {
	if g == nil {
		return nil, StatementID{}, artifact.ErrInvalid
	}
	shape := *g
	shape.Kind, shape.Version = grantKind, version
	if !shape.validShape() {
		return nil, StatementID{}, artifact.ErrInvalid
	}
	wire, err := artifact.EncodeBounded(&shape, limit)
	if err != nil {
		return nil, StatementID{}, err
	}
	return wire, StatementID(sha512.Sum384(wire)), nil
}

func DecodeGrantBody(wire []byte, limit int) (*Grant, StatementID, error) {
	var g Grant
	if err := artifact.DecodeBounded(wire, &g, limit); err != nil {
		return nil, StatementID{}, err
	}
	if !g.validShape() {
		return nil, StatementID{}, artifact.ErrInvalid
	}
	return &g, StatementID(sha512.Sum384(wire)), nil
}

type RecoverySeal struct {
	_   struct{} `cbor:",toarray"`
	To  DeviceID
	Enc []byte
	CT  []byte
}

type KeysHead struct {
	_          struct{} `cbor:",toarray"`
	Root       RecordRef
	Recovery   []RecoverySeal
	Roster     ObjectID
	Seats      ObjectID
	Tree       ObjectID
	Paths      ObjectID
	Generation uint64
	Skips      []RecordRef
}

// Anchor holds the unsigned statement's fields only. SnapshotDigest is
// opaque; its HMAC is not computed or authenticated by this codec.
type Anchor struct {
	_              struct{} `cbor:",toarray"`
	Kind           string
	Version        uint64
	Workspace      WorkspaceID
	Scope          ScopeID
	Grant          RecordRef
	Seq            uint64
	Previous       *RecordRef
	Horizon        *RecordRef
	Snapshot       ObjectID
	SnapshotDigest SnapshotDigest
	History        ObjectID
	Coverage       ObjectID
	Deletions      *ObjectID
	Keys           KeysHead
}

func (a *Anchor) validShape() bool {
	if a.Kind != anchorKind || a.Version != version || a.Keys.Recovery == nil || a.Keys.Skips == nil ||
		len(a.Keys.Skips) != bits.Len64(a.Seq) {
		return false
	}
	// A same-term previous is the signed skip at seq - 1. The first
	// Anchor can have a previous in an earlier term, not a skip within
	// its own term. Descendance of every link is a later verifier's job.
	if a.Seq != 0 && (a.Previous == nil || a.Keys.Skips[0] != *a.Previous) {
		return false
	}
	seen := make(map[DeviceID]bool, len(a.Keys.Recovery))
	for i := range a.Keys.Recovery {
		s := &a.Keys.Recovery[i]
		if len(s.Enc) == 0 || len(s.CT) == 0 || seen[s.To] {
			return false
		}
		seen[s.To] = true
	}
	return true
}

func EncodeAnchorBody(a *Anchor, limit int) ([]byte, StatementID, error) {
	if a == nil {
		return nil, StatementID{}, artifact.ErrInvalid
	}
	shape := *a
	shape.Kind, shape.Version = anchorKind, version
	if !shape.validShape() {
		return nil, StatementID{}, artifact.ErrInvalid
	}
	wire, err := artifact.EncodeBounded(&shape, limit)
	if err != nil {
		return nil, StatementID{}, err
	}
	return wire, StatementID(sha512.Sum384(wire)), nil
}

func DecodeAnchorBody(wire []byte, limit int) (*Anchor, StatementID, error) {
	var a Anchor
	if err := artifact.DecodeBounded(wire, &a, limit); err != nil {
		return nil, StatementID{}, err
	}
	if !a.validShape() {
		return nil, StatementID{}, artifact.ErrInvalid
	}
	return &a, StatementID(sha512.Sum384(wire)), nil
}
