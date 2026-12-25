package nextwire

import (
	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/signing"
)

type StatementKind string

const (
	RootStatement   StatementKind = rootKind
	GrantStatement  StatementKind = grantKind
	AnchorStatement StatementKind = anchorKind
	CommitStatement StatementKind = commitKind
	signatureDomain               = "enbu.sig.v1"
)

// taggedStatement is deterministic CBOR, distinct from the signed-record
// envelope. Its body is the exact deterministic statement bytes; the
// kind is separately tagged, not ambiguously concatenated.
type taggedStatement struct {
	_    struct{} `cbor:",toarray"`
	Kind StatementKind
	Body []byte
}

func signatureBody(kind StatementKind, body []byte, id DeviceID, limit int) ([]byte, error) {
	var err error
	switch kind {
	case RootStatement:
		_, _, err = DecodeRootBody(body, limit)
	case GrantStatement:
		_, _, err = DecodeGrantBody(body, limit)
	case AnchorStatement:
		_, _, err = DecodeAnchorBody(body, limit)
	case CommitStatement:
		var c *Commit
		c, err = decodeCommitBody(body, limit)
		if err == nil && c.Author != id {
			return nil, artifact.ErrAuthority
		}
	default:
		return nil, artifact.ErrInvalid
	}
	if err != nil {
		return nil, err
	}
	return artifact.EncodeBounded(&taggedStatement{Kind: kind, Body: body}, limit)
}

// SignStatement creates one cryptographic signature for a structurally
// valid supported statement. It binds the card identity to the signer's
// existing public key. It does not decide whether the device may sign the
// Root/Grant/Anchor or write a Commit; those are trust-plane decisions.
// The byte budget applies to the deterministic body and tagged transcript.
func SignStatement(kind StatementKind, body []byte, card *DeviceCard, signer signing.Signer, limit int) (Signature, error) {
	if signer == nil {
		return Signature{}, artifact.ErrInvalid
	}
	_, id, err := cardWire(card, limit)
	if err != nil {
		return Signature{}, err
	}
	if !signer.Public().Equal(card.Key) {
		return Signature{}, artifact.ErrAuthority
	}
	tagged, err := signatureBody(kind, body, id, limit)
	if err != nil {
		return Signature{}, err
	}
	value, err := signer.Sign(signatureDomain, tagged)
	if err != nil {
		return Signature{}, err
	}
	return Signature{Signer: id, Value: value}, nil
}

// VerifyStatementSignature checks one signature and its claimed device
// card. It does not validate Root thresholds, Grants, Anchor links, roster
// rights, or permit a pin update.
func VerifyStatementSignature(kind StatementKind, body []byte, sig Signature, card *DeviceCard, limit int) error {
	_, id, err := cardWire(card, limit)
	if err != nil {
		return err
	}
	if sig.Signer != id {
		return artifact.ErrAuthority
	}
	tagged, err := signatureBody(kind, body, id, limit)
	if err != nil {
		return err
	}
	return signing.Verify(card.Key, signatureDomain, tagged, sig.Value)
}
