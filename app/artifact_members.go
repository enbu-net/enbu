package app

import (
	"context"
	"encoding/hex"

	"github.com/enbu-net/enbu/pkg/apperr"
	"github.com/enbu-net/enbu/pkg/artifact"
)

type ArtifactEnrollment struct {
	Device  string `json:"device"`
	Request []byte `json:"request"`
}

func (a *App) ArtifactEnroll(ctx context.Context, where ArtifactLocation) (result ArtifactEnrollment, err error) {
	defer apperr.NormalizeInto(&err)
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
	id, err := artifact.DeviceAddress(dev.Signer.Public())
	if err != nil {
		return ArtifactEnrollment{}, err
	}
	wire, err := artifact.Enroll(workspace, dev.Signer, dev.Identity.Recipient().String())
	if err != nil {
		return ArtifactEnrollment{}, err
	}
	return ArtifactEnrollment{Device: hex.EncodeToString(id[:]), Request: wire}, nil
}

// ArtifactAdmit accepts a signed enrollment after the caller confirms the
// expected device ID via a trusted channel.
func (a *App) ArtifactAdmit(ctx context.Context, where ArtifactLocation, request []byte, expected artifact.Digest) (result artifact.Digest, err error) {
	defer apperr.NormalizeInto(&err)
	s, err := a.artifactSession(ctx, where)
	if err != nil {
		return artifact.Digest{}, err
	}
	defer s.close()
	var workspace artifact.ID
	if _, err := hex.Decode(workspace[:], []byte(where.Workspace)); err != nil {
		return artifact.Digest{}, err
	}
	p, err := artifact.VerifyEnrollment(workspace, request, expected)
	if err != nil {
		return artifact.Digest{}, err
	}
	id, err := s.Admit(ctx, s.device.Signer, s.device.Identity, p)
	if err != nil {
		return id, err
	}
	s.pin.Control = id
	return id, s.savePin()
}

func (a *App) ArtifactRemoveMember(ctx context.Context, where ArtifactLocation, device artifact.Digest) (result artifact.Digest, err error) {
	defer apperr.NormalizeInto(&err)
	s, err := a.artifactSession(ctx, where)
	if err != nil {
		return artifact.Digest{}, err
	}
	defer s.close()
	id, err := s.Remove(ctx, s.device.Signer, s.device.Identity, device)
	if err != nil {
		return id, err
	}
	s.pin.Control = id
	return id, s.savePin()
}

func (a *App) ArtifactGrantHistory(ctx context.Context, where ArtifactLocation, device, key artifact.Digest) (result artifact.Digest, err error) {
	defer apperr.NormalizeInto(&err)
	s, err := a.artifactSession(ctx, where)
	if err != nil {
		return artifact.Digest{}, err
	}
	defer s.close()
	id, err := s.GrantEarlierEpoch(ctx, s.device.Signer, s.device.Identity, device, key)
	if err != nil {
		return id, err
	}
	s.pin.Control = id
	return id, s.savePin()
}
