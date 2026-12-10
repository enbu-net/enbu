package artifact

import (
	"crypto/sha512"
	"encoding/hex"

	"github.com/enbu-net/enbu/pkg/signing"
)

const signatureDomain = "enbu.artifact.v2"
const commitKind = "enbu.commit"

type Commit struct {
	_         struct{} `cbor:",toarray"`
	Kind      string
	Version   uint64
	Workspace ID
	Scope     ID
	Control   Digest
	Keys      Digest
	Author    Digest
	Payload   Digest
}

type signed struct {
	_         struct{} `cbor:",toarray"`
	Body      []byte
	Signature []byte
}

func authorID(key signing.PublicKey) (Digest, error) {
	var id Digest
	if err := key.Validate(); err != nil {
		return id, err
	}
	_, err := hex.Decode(id[:], []byte(key.DeviceID()))
	return id, err
}

// Sign creates a content-addressed envelope for this payload and epoch.
func (c *Commit) Sign(signer signing.Signer) ([]byte, Digest, error) {
	id, err := authorID(signer.Public())
	if err != nil {
		return nil, Digest{}, err
	}
	body := *c
	body.Kind, body.Version, body.Author = commitKind, 2, id
	return signStatement(signer, &body)
}
func signStatement(signer signing.Signer, statement any) ([]byte, Digest, error) {
	encoded, err := encodeFrame(statement)
	if err != nil {
		return nil, Digest{}, err
	}
	sig, err := signer.Sign(signatureDomain, encoded)
	if err != nil {
		return nil, Digest{}, err
	}
	frame, err := encodeFrame(&signed{Body: encoded, Signature: sig})
	if err != nil {
		return nil, Digest{}, err
	}
	return frame, sha512.Sum384(frame), nil
}

// VerifyCommit checks a stored object against its link and an expected writer's
// key. The caller supplies the workspace and scope and verifies Control authority
// and the epoch before fetching or applying changes.
func VerifyCommit(frame []byte, link Digest, workspace, scope ID, key signing.PublicKey) (*Commit, error) {
	var body Commit
	if err := verifyStatement(frame, link, key, &body); err != nil {
		return nil, err
	}
	if body.Kind != commitKind || body.Version != 2 || body.Workspace != workspace || body.Scope != scope {
		return nil, ErrInvalid
	}
	id, err := authorID(key)
	if err != nil {
		return nil, err
	}
	if body.Author != id {
		return nil, ErrInvalid
	}
	return &body, nil
}

// verifyStatement authenticates the exact wire bytes before parsing the signed body.
func verifyStatement(frame []byte, link Digest, key signing.PublicKey, body any) error {
	if len(frame) > maxFrameBytes || sha512.Sum384(frame) != link {
		return ErrInvalid
	}
	var envelope signed
	if err := decodeFrame(frame, &envelope); err != nil {
		return err
	}
	if err := signing.Verify(key, signatureDomain, envelope.Body, envelope.Signature); err != nil {
		return err
	}
	return decodeFrame(envelope.Body, body)
}
