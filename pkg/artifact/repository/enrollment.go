package repository

import (
	"crypto/sha256"
	"crypto/sha512"
	"encoding/binary"
	"errors"
	"fmt"
	"time"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/signing"
)

const enrollKind = "enbu.enrollment"
const enrollmentVersion = 2
const enrollmentLifetime = 24 * time.Hour
const enrollmentClockSkew = 5 * time.Minute

var ErrEnrollmentExpired = errors.New("enrollment request expired")

// ErrEnrollmentNotYetValid is a request signed with an issue time more than the
// allowed skew ahead of the approving clock: one of the two clocks is wrong.
var ErrEnrollmentNotYetValid = fmt.Errorf("%w: enrollment request issued in the future", artifact.ErrInvalid)

type enrollment struct {
	_         struct{} `cbor:",toarray"`
	Kind      string
	Version   uint64
	Workspace artifact.ID
	Principal Principal
}

type expiringEnrollment struct {
	_         struct{} `cbor:",toarray"`
	Kind      string
	Version   uint64
	Workspace artifact.ID
	Principal Principal
	Issued    int64
}

type EnrollmentReview struct {
	ComparisonCode string
	ExpiresAt      time.Time
}

// Enroll signs the device's public identity, workspace and issue time.
func Enroll(workspace artifact.ID, signer signing.Signer, recipient string, now time.Time) ([]byte, EnrollmentReview, error) {
	p, err := NewPrincipal(signer.Public(), recipient)
	if err != nil {
		return nil, EnrollmentReview{}, err
	}
	e := expiringEnrollment{Kind: enrollKind, Version: enrollmentVersion, Workspace: workspace, Principal: p, Issued: now.Unix()}
	wire, _, err := signStatement(signer, &e)
	if err != nil {
		return nil, EnrollmentReview{}, err
	}
	return wire, enrollmentReview(wire, e.Issued), nil
}

// enrollmentCode is a short, supplemental comparison hint for the exact signed
// request. It never substitutes for the independently verified full device ID.
func enrollmentCode(wire []byte) string {
	sum := sha256.Sum256(wire)
	return fmt.Sprintf("%06d", binary.BigEndian.Uint32(sum[:4])%1_000_000)
}

// VerifyEnrollment checks the exact workspace, independently confirmed full ID,
// signature and, for version 2, the signed lifetime before returning a principal.
// A version 1 request was never time-bound; the empty review makes that explicit.
func VerifyEnrollment(workspace artifact.ID, wire []byte, expected artifact.Digest, now time.Time) (*Principal, EnrollmentReview, error) {
	var env signed
	if err := artifact.DecodeFrame(wire, &env); err != nil {
		return nil, EnrollmentReview{}, err
	}
	var e expiringEnrollment
	if err := artifact.DecodeFrame(env.Body, &e); err != nil {
		return verifyLegacyEnrollment(workspace, wire, env.Body, expected)
	}
	if e.Kind != enrollKind || e.Version != enrollmentVersion || e.Workspace != workspace {
		return nil, EnrollmentReview{}, artifact.ErrAuthority
	}
	p, err := verifyEnrollmentPrincipal(wire, e.Principal, expected, &e)
	if err != nil {
		return nil, EnrollmentReview{}, err
	}
	// Only read the clock claim after verifying that it was signed.
	if e.Issued > now.Add(enrollmentClockSkew).Unix() {
		return nil, EnrollmentReview{}, ErrEnrollmentNotYetValid
	}
	if e.Issued <= now.Add(-enrollmentLifetime).Unix() {
		return nil, EnrollmentReview{}, ErrEnrollmentExpired
	}
	return p, enrollmentReview(wire, e.Issued), nil
}

func enrollmentReview(wire []byte, issued int64) EnrollmentReview {
	return EnrollmentReview{ComparisonCode: enrollmentCode(wire), ExpiresAt: time.Unix(issued, 0).UTC().Add(enrollmentLifetime)}
}

func verifyLegacyEnrollment(workspace artifact.ID, wire, body []byte, expected artifact.Digest) (*Principal, EnrollmentReview, error) {
	var e enrollment
	if err := artifact.DecodeFrame(body, &e); err != nil {
		return nil, EnrollmentReview{}, err
	}
	if e.Kind != enrollKind || e.Version != 1 || e.Workspace != workspace {
		return nil, EnrollmentReview{}, artifact.ErrAuthority
	}
	p, err := verifyEnrollmentPrincipal(wire, e.Principal, expected, &e)
	return p, EnrollmentReview{}, err
}

func verifyEnrollmentPrincipal(wire []byte, claim Principal, expected artifact.Digest, body any) (*Principal, error) {
	if claim.Device != expected {
		return nil, artifact.ErrAuthority
	}
	p, err := NewPrincipal(claim.signingKey(), claim.Recipient)
	if err != nil {
		return nil, err
	}
	if p.Device != expected {
		return nil, artifact.ErrAuthority
	}
	if err := verifyStatement(wire, sha512.Sum384(wire), p.signingKey(), body); err != nil {
		return nil, err
	}
	return &p, nil
}
