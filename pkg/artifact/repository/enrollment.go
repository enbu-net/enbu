package repository

import (
	"crypto/sha512"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/signing"
)

const enrollKind = "enbu.enrollment"

type enrollment struct {
	_         struct{} `cbor:",toarray"`
	Kind      string
	Version   uint64
	Workspace artifact.ID
	Principal Principal
}

// Enroll signs the device's public identity and binds it to this workspace.
func Enroll(workspace artifact.ID, signer signing.Signer, recipient string) ([]byte, error) {
	p, err := NewPrincipal(signer.Public(), recipient)
	if err != nil {
		return nil, err
	}
	e := enrollment{Kind: enrollKind, Version: wireVersion, Workspace: workspace, Principal: p}
	wire, _, err := signStatement(signer, &e)
	return wire, err
}

func VerifyEnrollment(workspace artifact.ID, wire []byte, expected artifact.Digest) (*Principal, error) {
	var env signed
	var e enrollment
	if err := artifact.DecodeFrame(wire, &env); err != nil {
		return nil, err
	}
	if err := artifact.DecodeFrame(env.Body, &e); err != nil {
		return nil, err
	}
	if e.Kind != enrollKind || e.Version != wireVersion || e.Workspace != workspace || e.Principal.Device != expected {
		return nil, artifact.ErrAuthority
	}
	p, err := NewPrincipal(e.Principal.signingKey(), e.Principal.Recipient)
	if err != nil {
		return nil, err
	}
	if p.Device != expected {
		return nil, artifact.ErrAuthority
	}
	if err := verifyStatement(wire, sha512.Sum384(wire), p.signingKey(), &e); err != nil {
		return nil, err
	}
	return &p, nil
}
