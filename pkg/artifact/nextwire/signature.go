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
	JoinStatement   StatementKind = joinKind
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

// SignatureVerifier holds a canonical, structurally checked transcript.
// It verifies signatures independently of authorization; preparing it once
// avoids re-decoding a full Root for each included signer.
type SignatureVerifier struct {
	tagged []byte
	author *DeviceID
	limit  int
}

func PrepareSignatureVerifier(kind StatementKind, body []byte, limit int) (*SignatureVerifier, error) {
	var err error
	var author *DeviceID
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
		if err == nil {
			author = &c.Author
		}
	case JoinStatement:
		var id DeviceID
		_, id, err = decodeJoinRequestBody(body, limit)
		if err == nil {
			author = &id
		}
	default:
		return nil, artifact.ErrInvalid
	}
	if err != nil {
		return nil, err
	}
	tagged, err := artifact.EncodeBounded(&taggedStatement{Kind: kind, Body: body}, limit)
	if err != nil {
		return nil, err
	}
	return &SignatureVerifier{tagged: tagged, author: author, limit: limit}, nil
}

func (v *SignatureVerifier) allowsAuthor(id DeviceID) bool {
	return v.author == nil || *v.author == id
}

func signatureBody(kind StatementKind, body []byte, id DeviceID, limit int) ([]byte, error) {
	v, err := PrepareSignatureVerifier(kind, body, limit)
	if err != nil {
		return nil, err
	}
	if !v.allowsAuthor(id) {
		return nil, artifact.ErrAuthority
	}
	return v.tagged, nil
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

// Verify checks one signature and its claimed device card, without a role,
// threshold or trust-chain decision.
func (v *SignatureVerifier) Verify(sig Signature, card *DeviceCard) error {
	if v == nil || len(v.tagged) == 0 {
		return artifact.ErrInvalid
	}
	_, id, err := cardWire(card, v.limit)
	if err != nil {
		return err
	}
	if sig.Signer != id || !v.allowsAuthor(id) {
		return artifact.ErrAuthority
	}
	return signing.Verify(card.Key, signatureDomain, v.tagged, sig.Value)
}

// VerifyStatementSignature checks one signature and its claimed device
// card. It does not validate Root thresholds, Grants, Anchor links, roster
// rights, or permit a pin update.
func VerifyStatementSignature(kind StatementKind, body []byte, sig Signature, card *DeviceCard, limit int) error {
	v, err := PrepareSignatureVerifier(kind, body, limit)
	if err != nil {
		return err
	}
	return v.Verify(sig, card)
}
