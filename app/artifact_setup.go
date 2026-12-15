package app

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"

	"github.com/enbu-net/enbu/pkg/apperr"
	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/repository"
)

// InitArtifactRepository reserves the descriptor before publishing and leaves
// existing projects untouched.
func (a *App) InitArtifactRepository(ctx context.Context, path, storageURL string) (result ArtifactLocation, err error) {
	defer normalizeError(&err)
	if _, err := os.Lstat(filepath.Join(filepath.Dir(path), "enbu.toml")); !errors.Is(err, os.ErrNotExist) {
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
	Device  string                    `json:"device"`
	Request string                    `json:"request"`
	Review  ArtifactEnrollmentDetails `json:"review"`
}

func (a *App) ArtifactRequestDocument(ctx context.Context, l ArtifactLocation) (result ArtifactJoinRequest, err error) {
	defer normalizeError(&err)
	enrollment, err := a.ArtifactEnroll(ctx, l)
	if err != nil {
		return result, err
	}
	raw, err := json.Marshal(enrollment)
	if err != nil {
		return result, err
	}
	return ArtifactJoinRequest{Device: enrollment.Device, Request: string(raw), Review: enrollment.Review}, nil
}

func (a *App) AdmitArtifactRequest(ctx context.Context, l ArtifactLocation, request, device string) (result artifact.Digest, err error) {
	defer normalizeError(&err)
	return a.admitArtifactRequest(ctx, l, request, device, nil)
}

// AdmitScopedArtifactRequest admits a verified device only to the active
// scope with the named built-in role. It never assigns a workspace role.
func (a *App) AdmitScopedArtifactRequest(ctx context.Context, l ArtifactLocation, request, device, scope, role string) (result artifact.Digest, err error) {
	defer normalizeError(&err)
	if role != repository.ScopedViewerRole && role != repository.ScopedEditorRole {
		return result, apperr.New(apperr.CodeInvalidArgument, "choose the viewer or editor scope role", nil)
	}
	selection := scopedAdmission{role: role}
	if err := parseArtifactSelection(scope, selection.scope[:]); err != nil {
		return result, err
	}
	if scope != l.Scope {
		return result, apperr.New(apperr.CodeInvalidArgument, "the scope must match the active workspace scope", nil)
	}
	return a.admitArtifactRequest(ctx, l, request, device, &selection)
}

func (a *App) admitArtifactRequest(ctx context.Context, l ArtifactLocation, request, device string, scope *scopedAdmission) (result artifact.Digest, err error) {
	var expected artifact.Digest
	if err := parseArtifactSelection(device, expected[:]); err != nil {
		return result, err
	}
	enrollment, err := decodeEnrollmentDocument(request)
	if err != nil {
		return result, err
	}
	if enrollment.Device != device {
		return result, apperr.New(apperr.CodeInvalidArgument, "check the join request and device ID", nil)
	}
	return a.artifactAdmit(ctx, l, enrollment.Request, expected, scope)
}

func decodeEnrollmentDocument(request string) (ArtifactEnrollment, error) {
	var document ArtifactEnrollment
	if len(request) > 64<<10 || json.Unmarshal([]byte(request), &document) != nil || len(document.Request) == 0 {
		return ArtifactEnrollment{}, apperr.New(apperr.CodeInvalidArgument, "check the join request document", nil)
	}
	return document, nil
}

// InspectArtifactEnrollment verifies the pasted document for review without
// loading storage or approving it. Only approval checks the independent ID.
func (a *App) InspectArtifactEnrollment(l ArtifactLocation, request string) (result ArtifactEnrollmentDetails, err error) {
	defer normalizeError(&err)
	document, err := decodeEnrollmentDocument(request)
	if err != nil {
		return result, err
	}
	var workspace artifact.ID
	if err := parseArtifactSelection(l.Workspace, workspace[:]); err != nil {
		return result, err
	}
	var claimed artifact.Digest
	if err := parseArtifactSelection(document.Device, claimed[:]); err != nil {
		return result, err
	}
	_, review, err := repository.VerifyEnrollment(workspace, document.Request, claimed, a.clock().Now())
	if err != nil {
		return result, err
	}
	return enrollmentDetails(review), nil
}
