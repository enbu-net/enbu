package repository

import (
	"errors"
	"testing"
	"time"

	"github.com/enbu-net/enbu/pkg/artifact"
)

func TestEnrollmentReviewAndExpiry(t *testing.T) {
	t.Parallel()
	principal, key, signer := cutDevice(t, 1)
	workspace := artifact.ID{1}
	now := time.Date(2026, 12, 16, 1, 0, 0, 0, time.UTC)
	wire, issued, err := Enroll(workspace, signer, key.PublicKey, now)
	if err != nil {
		t.Fatal(err)
	}
	var e signed
	if err := artifact.DecodeFrame(wire, &e); err != nil {
		t.Fatal(err)
	}
	if _, _, err := verifyLegacyEnrollment(workspace, wire, e.Body, principal.Device); err == nil {
		t.Fatal("the version 1 parser accepted a version 2 request")
	}
	p, reviewed, err := VerifyEnrollment(workspace, wire, principal.Device, now.Add(enrollmentLifetime-time.Second))
	if err != nil || p == nil || p.Device != principal.Device || reviewed != issued ||
		len(reviewed.ComparisonCode) != 6 || reviewed.ExpiresAt != now.Add(24*time.Hour) {
		t.Fatalf("principal %v, review %+v, error %v", p, reviewed, err)
	}
	if _, _, err := VerifyEnrollment(workspace, wire, principal.Device, reviewed.ExpiresAt); !errors.Is(err, ErrEnrollmentExpired) {
		t.Fatalf("at deadline: %v", err)
	}
	if _, _, err := VerifyEnrollment(workspace, wire, artifact.Digest{7}, now); !errors.Is(err, artifact.ErrAuthority) {
		t.Fatalf("mismatched device ID: %v", err)
	}
	if _, _, err := VerifyEnrollment(artifact.ID{2}, wire, principal.Device, now); !errors.Is(err, artifact.ErrAuthority) {
		t.Fatalf("wrong workspace: %v", err)
	}
	if _, _, err := VerifyEnrollment(workspace, wire, principal.Device, now.Add(-enrollmentClockSkew-time.Second)); !errors.Is(err, ErrEnrollmentNotYetValid) {
		t.Fatalf("clock more than five minutes early: %v", err)
	}
}

func TestLegacyEnrollmentStillRequiresFullDeviceID(t *testing.T) {
	t.Parallel()
	principal, _, signer := cutDevice(t, 1)
	workspace := artifact.ID{1}
	old := enrollment{Kind: enrollKind, Version: 1, Workspace: workspace, Principal: principal}
	wire, _, err := signStatement(signer, &old)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 16, 1, 0, 0, 0, time.UTC)
	p, review, err := VerifyEnrollment(workspace, wire, principal.Device, now)
	if err != nil || p == nil || p.Device != principal.Device || review != (EnrollmentReview{}) {
		t.Fatalf("legacy principal %v, review %+v, error %v", p, review, err)
	}
	if _, _, err := VerifyEnrollment(workspace, wire, artifact.Digest{7}, now); !errors.Is(err, artifact.ErrAuthority) {
		t.Fatalf("legacy mismatched device ID: %v", err)
	}
}
