package app

import (
	"context"
	"errors"

	"github.com/enbu-net/enbu/pkg/apperr"
	"github.com/enbu-net/enbu/pkg/identity"
	"github.com/enbu-net/enbu/pkg/keystore"
)

func (a *App) CreateIdentity(ctx context.Context) (info identity.PublicInfo, warning string, err error) {
	defer normalizeError(&err)
	loc, err := a.ArtifactLocation()
	if err != nil {
		return info, "", err
	}
	d, info, warning, err := a.Identities.Create(ctx, loc.Workspace)
	if err != nil {
		return info, warning, identityError(err)
	}
	return info, warning, d.Close()
}

func (a *App) IdentityInfo(ctx context.Context) (info identity.PublicInfo, err error) {
	defer normalizeError(&err)
	loc, err := a.ArtifactLocation()
	if err != nil {
		return info, err
	}
	info, err = a.Identities.Info(ctx, loc.Workspace)
	if err != nil {
		return info, identityError(err)
	}
	return info, nil
}

func (a *App) DiagnoseIdentity(ctx context.Context) identity.Diagnosis {
	return a.Identities.Doctor(ctx)
}

func identityError(err error) error {
	var unavailable *identity.UnavailableError
	if !errors.As(err, &unavailable) {
		return err
	}
	if errors.Is(err, keystore.ErrLocked) {
		return apperr.Wrap(apperr.CodeKeyringLocked, unavailable.Reason, err, nil)
	}
	return apperr.Wrap(apperr.CodeIdentityUnavailable,
		"no usable identity backend on this device: "+unavailable.Reason, err, apperr.Params{"reason": unavailable.Reason})
}
