package artifact

import (
	"crypto/sha512"

	"github.com/enbu-net/enbu/pkg/signing"
)

const enrollKind = "enbu.enrollment"

type enrollment struct {
	_         struct{} `cbor:",toarray"`
	Kind      string
	Version   uint64
	Workspace ID
	Principal Principal
}

// Enroll signs the device's public identity and binds it to this workspace.
func Enroll(workspace ID, signer signing.Signer, recipient string) ([]byte, error) {
	p, err := NewPrincipal(signer.Public(), recipient)
	if err != nil {
		return nil, err
	}
	e := enrollment{Kind: enrollKind, Version: 2, Workspace: workspace, Principal: p}
	wire, _, err := signStatement(signer, &e)
	return wire, err
}

func VerifyEnrollment(workspace ID, wire []byte, expected Digest) (*Principal, error) {
	var env signed
	var e enrollment
	if err := decodeFrame(wire, &env); err != nil {
		return nil, err
	}
	if err := decodeFrame(env.Body, &e); err != nil {
		return nil, err
	}
	if e.Kind != enrollKind || e.Version != 2 || e.Workspace != workspace || e.Principal.Device != expected {
		return nil, ErrAuthority
	}
	p, err := NewPrincipal(e.Principal.signingKey(), e.Principal.Recipient)
	if err != nil {
		return nil, err
	}
	if p.Device != expected {
		return nil, ErrAuthority
	}
	if err := verifyStatement(wire, sha512.Sum384(wire), p.signingKey(), &e); err != nil {
		return nil, err
	}
	return &p, nil
}
