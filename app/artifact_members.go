package app

import (
	"context"
	"crypto/sha512"
	"encoding/hex"

	"github.com/enbu-net/enbu/pkg/apperr"
	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/repository"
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
	id, err := repository.DeviceAddress(dev.Signer.Public())
	if err != nil {
		return ArtifactEnrollment{}, err
	}
	wire, err := repository.Enroll(workspace, dev.Signer, dev.Identity.Recipient().String())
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
	p, err := repository.VerifyEnrollment(workspace, request, expected)
	if err != nil {
		return artifact.Digest{}, err
	}
	return a.changeControl(ctx, where, s, []artifact.Digest{s.ControlID()}, controlRequest("admit", expected, sha512.Sum384(request)), func() (artifact.Digest, error) {
		return s.Admit(ctx, s.device.Signer, s.device.Identity, p)
	})
}

func (a *App) ArtifactRemoveMember(ctx context.Context, where ArtifactLocation, device artifact.Digest) (result artifact.Digest, err error) {
	defer apperr.NormalizeInto(&err)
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
	defer apperr.NormalizeInto(&err)
	s, err := a.artifactSession(ctx, where)
	if err != nil {
		return artifact.Digest{}, err
	}
	defer s.close()
	return a.changeControl(ctx, where, s, []artifact.Digest{s.ControlID()}, controlRequest("history", device, key), func() (artifact.Digest, error) {
		return s.GrantEarlierEpoch(ctx, s.device.Signer, s.device.Identity, device, key)
	})
}
