package repository

import (
	"crypto/sha512"
	"encoding/hex"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/signing"
)

const wireVersion = 1

const signatureDomain = "enbu.artifact.v1"
const commitKind = "enbu.commit"

type Commit struct {
	_         struct{} `cbor:",toarray"`
	Kind      string
	Version   uint64
	Workspace artifact.ID
	Scope     artifact.ID
	Control   artifact.Digest
	Keys      artifact.Digest
	Author    artifact.Digest
	Payload   artifact.Digest
}

type signed struct {
	_         struct{} `cbor:",toarray"`
	Body      []byte
	Signature []byte
}

func authorID(key signing.PublicKey) (artifact.Digest, error) {
	var id artifact.Digest
	if err := key.Validate(); err != nil {
		return id, err
	}
	_, err := hex.Decode(id[:], []byte(key.DeviceID()))
	return id, err
}

// Sign creates a content-addressed envelope for this payload and epoch.
func (c *Commit) Sign(signer signing.Signer) ([]byte, artifact.Digest, error) {
	id, err := authorID(signer.Public())
	if err != nil {
		return nil, artifact.Digest{}, err
	}
	body := *c
	body.Kind, body.Version, body.Author = commitKind, wireVersion, id
	return signStatement(signer, &body)
}
func signStatement(signer signing.Signer, statement any) ([]byte, artifact.Digest, error) {
	limit := statementLimit(statement)
	encoded, err := artifact.EncodeBounded(statement, limit)
	if err != nil {
		return nil, artifact.Digest{}, err
	}
	sig, err := signer.Sign(signatureDomain, encoded)
	if err != nil {
		return nil, artifact.Digest{}, err
	}
	frame, err := artifact.EncodeBounded(&signed{Body: encoded, Signature: sig}, limit)
	if err != nil {
		return nil, artifact.Digest{}, err
	}
	return frame, sha512.Sum384(statementRoot(frame)), nil
}

// VerifyCommit checks a stored object against its link and an expected writer's
// key. The caller supplies the workspace and scope and verifies Control authority
// and the epoch before fetching or applying changes.
func VerifyCommit(frame []byte, link artifact.Digest, workspace, scope artifact.ID, key signing.PublicKey) (*Commit, error) {
	return verifyCommit(frame, link, workspace, scope, func(*Commit) (signing.PublicKey, error) { return key, nil })
}

// verifyCommit decodes once. The lookup is constrained to choosing the
// verification key. No payload link is returned until the signature verifies.
func verifyCommit(frame []byte, link artifact.Digest, workspace, scope artifact.ID, writer func(*Commit) (signing.PublicKey, error)) (*Commit, error) {
	if len(frame) > artifact.MaxFrameBytes || sha512.Sum384(frame) != link {
		return nil, artifact.ErrInvalid
	}
	var envelope signed
	var body Commit
	if artifact.DecodeFrame(frame, &envelope) != nil || artifact.DecodeFrame(envelope.Body, &body) != nil {
		return nil, artifact.ErrInvalid
	}
	if body.Kind != commitKind || body.Version != wireVersion || body.Workspace != workspace || body.Scope != scope {
		return nil, artifact.ErrInvalid
	}
	key, err := writer(&body)
	if err != nil {
		return nil, err
	}
	if err := signing.Verify(key, signatureDomain, envelope.Body, envelope.Signature); err != nil {
		return nil, err
	}
	id, err := authorID(key)
	if err != nil {
		return nil, err
	}
	if body.Author != id {
		return nil, artifact.ErrInvalid
	}
	return &body, nil
}

// commitWriter checks the historical authorization and the epoch selected
// by the referenced Control, even when the repository has since advanced.
func (c *Controls) commitWriter(commit *Commit) (signing.PublicKey, error) {
	control := c.records[commit.Control]
	if control == nil {
		return signing.PublicKey{}, artifact.ErrAuthority
	}
	scope := control.control.space(commit.Scope)
	if scope == nil || scope.Keys != commit.Keys {
		return signing.PublicKey{}, artifact.ErrAuthority
	}
	return control.Writer(commit.Scope, commit.Author)
}

// verifyStatement authenticates the exact wire bytes before parsing the signed body.
func verifyStatement(frame []byte, link artifact.Digest, key signing.PublicKey, body any) error {
	limit := statementLimit(body)
	if len(frame) > limit || sha512.Sum384(statementRoot(frame)) != link {
		return artifact.ErrInvalid
	}
	return verifyAddressedStatement(frame, key, body, limit)
}

// verifyAddressedStatement decodes and authenticates a statement whose exact
// address has already been checked. It never skips canonical decoding or
// signature verification.
func verifyAddressedStatement(frame []byte, key signing.PublicKey, body any, limit int) error {
	var envelope signed
	if err := artifact.DecodeBounded(frame, &envelope, limit); err != nil {
		return err
	}
	if err := signing.Verify(key, signatureDomain, envelope.Body, envelope.Signature); err != nil {
		return err
	}
	return artifact.DecodeBounded(envelope.Body, body, limit)
}
