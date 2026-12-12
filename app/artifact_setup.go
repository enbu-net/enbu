package app

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"

	"github.com/enbu-net/enbu/pkg/apperr"
	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/config"
)

// InitArtifactRepository reserves the descriptor before publishing. A v1
// workspace must remain discoverable even if its configuration is incomplete.
func (a *App) InitArtifactRepository(ctx context.Context, path, storageURL string) (result ArtifactLocation, err error) {
	defer apperr.NormalizeInto(&err)
	if _, err := os.Lstat(filepath.Join(filepath.Dir(path), config.FileName)); !errors.Is(err, os.ErrNotExist) {
		if err == nil {
			return result, apperr.New(apperr.CodeConflict, "workspace already configured", nil)
		}
		return result, err
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if errors.Is(err, os.ErrExist) {
		return result, apperr.Wrap(apperr.CodeConflict, "descriptor already exists", err, nil)
	}
	if err != nil {
		return result, err
	}
	defer func() {
		if err != nil {
			discardDescriptor(f)
		}
	}()
	loc, err := a.ArtifactInit(ctx, storageURL)
	if err != nil {
		return result, err
	}
	if err := json.NewEncoder(f).Encode(&loc); err != nil {
		return result, err
	}
	if err := f.Sync(); err != nil {
		return result, err
	}
	if err := f.Close(); err != nil {
		return result, err
	}
	return loc, nil
}

func discardDescriptor(f *os.File) {
	info, err := f.Stat()
	_ = f.Close()
	current, statErr := os.Lstat(f.Name())
	if err == nil && statErr == nil && os.SameFile(info, current) {
		_ = os.Remove(f.Name())
	}
}

// ArtifactJoinRequest keeps the CLI's entire request document available to
// copy. The administrator enters the expected device ID separately.
type ArtifactJoinRequest struct {
	Device  string `json:"device"`
	Request string `json:"request"`
}

func (a *App) ArtifactRequestDocument(ctx context.Context, l ArtifactLocation) (result ArtifactJoinRequest, err error) {
	defer apperr.NormalizeInto(&err)
	enrollment, err := a.ArtifactEnroll(ctx, l)
	if err != nil {
		return result, err
	}
	raw, err := json.Marshal(enrollment)
	if err != nil {
		return result, err
	}
	return ArtifactJoinRequest{Device: enrollment.Device, Request: string(raw)}, nil
}

func (a *App) AdmitArtifactRequest(ctx context.Context, l ArtifactLocation, request, device string) (result artifact.Digest, err error) {
	defer apperr.NormalizeInto(&err)
	var expected artifact.Digest
	if err := parseArtifactSelection(device, expected[:]); err != nil {
		return result, err
	}
	var enrollment ArtifactEnrollment
	if len(request) > 64<<10 || json.Unmarshal([]byte(request), &enrollment) != nil ||
		len(enrollment.Request) == 0 || enrollment.Device != device {
		return result, apperr.New(apperr.CodeInvalidArgument, "check the join request and device ID", nil)
	}
	return a.ArtifactAdmit(ctx, l, enrollment.Request, expected)
}
