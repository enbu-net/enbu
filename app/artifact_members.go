package app

import (
	"context"
	"crypto/sha512"
	"encoding/hex"
	"errors"
	"time"

	"github.com/enbu-net/enbu/pkg/apperr"
	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/repository"
)

type ArtifactEnrollment struct {
	Device  string                    `json:"device"`
	Request []byte                    `json:"request"`
	Review  ArtifactEnrollmentDetails `json:"-"`
}

// ArtifactEnrollmentDetails is display metadata from the verified request,
// never a proof of identity. The zero value is a legacy version 1 request.
type ArtifactEnrollmentDetails struct {
	ComparisonCode string `json:"comparison_code,omitempty"`
	ExpiresAt      string `json:"expires_at,omitempty"`
}

func enrollmentDetails(review repository.EnrollmentReview) ArtifactEnrollmentDetails {
	if review.ExpiresAt.IsZero() {
		return ArtifactEnrollmentDetails{}
	}
	return ArtifactEnrollmentDetails{ComparisonCode: review.ComparisonCode, ExpiresAt: review.ExpiresAt.Format(time.RFC3339)}
}

// verifyEnrollment reports a request that cannot be decoded or whose
// signature does not verify as a mistake in the pasted request rather than an
// internal failure. Expiry, clock and authority failures keep their codes.
func verifyEnrollment(workspace artifact.ID, request []byte, expected artifact.Digest, now time.Time) (*repository.Principal, repository.EnrollmentReview, error) {
	p, review, err := repository.VerifyEnrollment(workspace, request, expected, now)
	if err == nil || errors.Is(err, repository.ErrEnrollmentExpired) ||
		errors.Is(err, repository.ErrEnrollmentNotYetValid) || errors.Is(err, artifact.ErrAuthority) {
		return p, review, err
	}
	return nil, repository.EnrollmentReview{}, apperr.Wrap(apperr.CodeInvalidArgument, "check the join request document", err, nil)
}

func (a *App) ArtifactEnroll(ctx context.Context, where ArtifactLocation) (result ArtifactEnrollment, err error) {
	defer normalizeError(&err)
	if _, _, err := where.addresses(); err != nil {
		return ArtifactEnrollment{}, err
	}
	var workspace artifact.ID
	if _, err := hex.Decode(workspace[:], []byte(where.Workspace)); err != nil {
		return ArtifactEnrollment{}, err
	}
	dev, _, _, err := a.Identities.Create(ctx, where.Workspace)
	if err != nil {
		return ArtifactEnrollment{}, err
	}
	defer dev.Close()
	id, err := repository.DeviceAddress(dev.Signer.Public())
	if err != nil {
		return ArtifactEnrollment{}, err
	}
	wire, review, err := repository.Enroll(workspace, dev.Signer, dev.Identity.Recipient().String(), a.clock().Now())
	if err != nil {
		return ArtifactEnrollment{}, err
	}
	return ArtifactEnrollment{Device: hex.EncodeToString(id[:]), Request: wire, Review: enrollmentDetails(review)}, nil
}

// ArtifactAdmit accepts a signed enrollment after the caller confirms the
// expected device ID via a trusted channel.
func (a *App) ArtifactAdmit(ctx context.Context, where ArtifactLocation, request []byte, expected artifact.Digest) (result artifact.Digest, err error) {
	defer normalizeError(&err)
	return a.artifactAdmit(ctx, where, request, expected, nil)
}

type scopedAdmission struct {
	scope artifact.ID
	role  string
}

func (a *App) artifactAdmit(ctx context.Context, where ArtifactLocation, request []byte, expected artifact.Digest, scoped *scopedAdmission) (artifact.Digest, error) {
	s, err := a.artifactSession(ctx, where)
	if err != nil {
		return artifact.Digest{}, err
	}
	defer s.close()
	var workspace artifact.ID
	if _, err := hex.Decode(workspace[:], []byte(where.Workspace)); err != nil {
		return artifact.Digest{}, err
	}
	p, _, err := verifyEnrollment(workspace, request, expected, a.clock().Now())
	if err != nil {
		return artifact.Digest{}, err
	}
	digest := sha512.Sum384(request)
	op := controlRequest("admit", expected, digest)
	if scoped != nil {
		op = controlRequest("admit-"+scoped.role, expected, digest, sha512.Sum384(scoped.scope[:]))
	}
	return a.changeControl(ctx, where, s, []artifact.Digest{s.ControlID()}, op, func() (artifact.Digest, error) {
		if scoped == nil {
			return s.Admit(ctx, s.device.Signer, s.device.Identity, p)
		}
		return s.AdmitScoped(ctx, s.device.Signer, s.device.Identity, p, scoped.scope, scoped.role)
	})
}

func (a *App) ArtifactRemoveMember(ctx context.Context, where ArtifactLocation, device artifact.Digest) (result artifact.Digest, err error) {
	defer normalizeError(&err)
	s, err := a.artifactSession(ctx, where)
	if err != nil {
		return artifact.Digest{}, err
	}
	defer s.close()
	return a.changeControl(ctx, where, s, []artifact.Digest{s.ControlID()}, controlRequest("remove-member", device), func() (artifact.Digest, error) {
		return s.Remove(ctx, s.device.Signer, s.device.Identity, device)
	})
}

func (a *App) ArtifactGrantHistory(ctx context.Context, where ArtifactLocation, device, key artifact.Digest) (result artifact.Digest, err error) {
	defer normalizeError(&err)
	s, err := a.artifactSession(ctx, where)
	if err != nil {
		return artifact.Digest{}, err
	}
	defer s.close()
	return a.changeControl(ctx, where, s, []artifact.Digest{s.ControlID()}, controlRequest("history", device, key), func() (artifact.Digest, error) {
		return s.GrantEarlierEpoch(ctx, s.device.Signer, s.device.Identity, device, key)
	})
}
