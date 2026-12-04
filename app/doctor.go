package app

import (
	"context"
	"errors"
	"slices"
	"time"

	"github.com/enbu-net/enbu/pkg/apperr"
	enbuauth "github.com/enbu-net/enbu/pkg/auth"
	"github.com/enbu-net/enbu/pkg/clock"
	"github.com/enbu-net/enbu/pkg/config"
	"github.com/enbu-net/enbu/pkg/identity"
	githubprovider "github.com/enbu-net/enbu/pkg/provider/github"
	"github.com/enbu-net/enbu/pkg/storage"
	"github.com/enbu-net/enbu/pkg/wsp"
	"github.com/opencontainers/go-digest"
)

// DiagnosticCheck contains only safe descriptions and error codes, never
// provider response bodies, credentials, or decrypted secret names and values.
type DiagnosticCheck struct {
	Name        CheckName   `json:"name"`
	Environment string      `json:"environment,omitempty"`
	Status      CheckStatus `json:"status"`
	Message     string      `json:"message"`
	Code        apperr.Code `json:"code,omitempty"`
}

// CheckName names what a diagnostic check looks at.
type CheckName string

const (
	CheckIdentityBackend CheckName = "identity_backend"
	CheckConfig          CheckName = "config"
	CheckStorage         CheckName = "storage"
	CheckControl         CheckName = "control"
	CheckEnvironments    CheckName = "environments"
	CheckHistory         CheckName = "history"
	CheckGitHubAuth      CheckName = "github_auth"
	CheckMembership      CheckName = "membership"
	CheckEncryptionKey   CheckName = "encryption_key"
	CheckDecrypt         CheckName = "decrypt"
	CheckConflicts       CheckName = "conflicts"
)

// CheckStatus is the outcome of a diagnostic check. Only CheckFail makes the
// report unhealthy.
type CheckStatus string

const (
	CheckOK   CheckStatus = "ok"
	CheckWarn CheckStatus = "warn"
	CheckFail CheckStatus = "fail"
	CheckSkip CheckStatus = "skip"
)

type DoctorReport struct {
	identity.Diagnosis
	GitHubCredentials enbuauth.CredentialDiagnosis `json:"github_credentials"`
	Healthy           bool                         `json:"healthy"`
	Checks            []DiagnosticCheck            `json:"checks"`
}

func (r *DoctorReport) add(name CheckName, env string, status CheckStatus, message string, err error) {
	c := DiagnosticCheck{Name: name, Environment: env, Status: status, Message: message}
	if err != nil {
		c.Code = apperr.CodeOf(apperr.Normalize(err))
	}
	if status == CheckFail {
		r.Healthy = false
	}
	r.Checks = append(r.Checks, c)
}

// addIdentityBackend says where a new identity would go, or what the person
// must fix first: hardware they may not use, a locked keyring, or none. It
// follows ENBU_IDENTITY_BACKEND: hardware never falls back, keyring never uses
// the hardware.
func (r *DoctorReport) addIdentityBackend() {
	hardware := r.Mode != identity.ModeKeyring && r.Available
	keyring := r.Mode != identity.ModeHardware && (r.Mode == identity.ModeKeyring || !r.Denied) && r.FallbackAvailable
	switch {
	case r.ModeError != "":
		r.add(CheckIdentityBackend, "", CheckFail, "ENBU_IDENTITY_BACKEND is not valid: "+r.ModeError+".",
			apperr.New(apperr.CodeInvalidArgument, r.ModeError, nil))
	case r.WSL != nil && r.WSL.Error != "":
		r.add(CheckIdentityBackend, "", CheckWarn, "Inside WSL, enbu keeps its keys in Windows, and the Windows enbu.exe cannot be used: "+r.WSL.Error,
			apperr.New(apperr.CodeIdentityUnavailable, r.WSL.Error, nil))
	case hardware:
		r.add(CheckIdentityBackend, "", CheckOK, "New identities use the hardware ("+r.Backend+")"+inWindows(r)+".", nil)
	case keyring:
		r.add(CheckIdentityBackend, "", CheckOK, "New identities use a software key in the OS keyring"+inWindows(r)+".", nil)
	case r.Mode == identity.ModeHardware:
		r.add(CheckIdentityBackend, "", CheckWarn, "ENBU_IDENTITY_BACKEND=hardware, but the hardware ("+r.Backend+") is unavailable: "+r.Reason+".",
			apperr.New(apperr.CodeIdentityUnavailable, r.Reason, nil))
	case r.Mode != identity.ModeKeyring && r.Denied:
		r.add(CheckIdentityBackend, "", CheckWarn, "The hardware ("+r.Backend+") exists but this user may not use it, and enbu does not fall back to a software key: "+r.Reason+". Or set ENBU_IDENTITY_BACKEND=keyring to use the OS keyring.",
			apperr.New(apperr.CodeIdentityUnavailable, r.Reason, nil))
	case r.WSL != nil:
		r.add(CheckIdentityBackend, "", CheckWarn, "Windows has no usable hardware and no Credential Manager for a software key: "+r.KeyringReason+". Run enbu.exe doctor in Windows.",
			apperr.New(apperr.CodeIdentityUnavailable, r.KeyringReason, nil))
	case r.KeyringLocked:
		r.add(CheckIdentityBackend, "", CheckWarn, "The OS keyring is locked. Unlock it (log in to the desktop, or run gnome-keyring-daemon --unlock) and retry.",
			apperr.New(apperr.CodeKeyringLocked, r.KeyringReason, nil))
	default:
		r.add(CheckIdentityBackend, "", CheckWarn, "No usable hardware and no OS keyring. Install and unlock a Secret Service (GNOME Keyring or KWallet) to keep a software key.",
			apperr.New(apperr.CodeIdentityUnavailable, r.KeyringReason, nil))
	}
}

// inWindows names the Windows side when WSL hands its keys to enbu.exe.
func inWindows(r *DoctorReport) string {
	if r.WSL == nil {
		return ""
	}
	return " of Windows, through " + r.WSL.Exe
}

// Diagnose checks all configured environments without publishing data,
// creating keys, promoting keys, or advancing trust pins and checkpoints.
// Successful execution produces a report even when individual checks fail.
// The caller controls the overall budget: retained histories have no fixed size.
func (a *App) Diagnose(ctx context.Context) DoctorReport {
	return a.diagnose(ctx, func(ctx context.Context, token string) error {
		_, err := githubprovider.NewClient(token).GetUser(ctx)
		return err
	})
}

func (a *App) diagnose(ctx context.Context, validateToken func(context.Context, string) error) DoctorReport {
	r := DoctorReport{Healthy: true, Checks: []DiagnosticCheck{}, GitHubCredentials: enbuauth.DiagnoseCredentials()}
	if a.Identities != nil {
		r.Diagnosis = a.DiagnoseIdentity(ctx)
		r.addIdentityBackend()
	}
	cfg, err := a.loadProject()
	if err != nil {
		status := CheckFail
		if apperr.Is(err, apperr.CodeConfigNotFound) {
			status = CheckSkip
		}
		r.add(CheckConfig, "", status, "No readable workspace configuration; workspace checks were skipped.", err)
		return r
	}
	if err := validateDoctorConfig(cfg); err != nil {
		r.add(CheckConfig, "", CheckFail, "Workspace configuration is invalid.", err)
		return r
	}
	r.add(CheckConfig, "", CheckOK, "enbu.toml names a workspace and its trust root.", nil)
	a.diagnoseAuth(ctx, cfg, &r, validateToken)
	store, err := a.openStorage(cfg)
	if err == nil {
		_, err = store.Discover(ctx, storage.KindControl, "")
	}
	if err != nil {
		r.add(CheckStorage, "", CheckFail, "Cannot read the configured storage; control and environment checks were skipped.", err)
		return r
	}
	r.add(CheckStorage, "", CheckOK, "Storage listing is accessible (write access is not tested).", nil)
	s := &session{app: a, store: store, cfg: cfg, workspace: cfg.WorkspaceID, diagnostic: true}
	defer s.Close()
	if err := a.verifyControl(ctx, s); err != nil {
		r.add(CheckControl, "", CheckFail, "Control signatures, trust root or rollback protection failed; environment checks were skipped.", err)
		return r
	}
	if s.head == nil {
		r.add(CheckControl, "", CheckFail, "Control has competing heads; an admin of every head joins them on their next enbu operation.", wspError(&wsp.ForkError{Heads: s.view.Heads}))
		return r
	}
	r.add(CheckControl, "", CheckOK, "Control signatures, trust pins and checkpoint are valid.", nil)
	a.diagnoseDevice(ctx, s, &r)
	if err := s.loadEnvironments(ctx); err != nil {
		r.add(CheckEnvironments, "", CheckFail, "Cannot list the environments storage holds.", err)
		return r
	}
	names := s.cfg.EnvironmentNames()
	for _, name := range names {
		if ctx.Err() != nil {
			r.add(CheckHistory, name, CheckFail, "Diagnosis was cancelled or timed out.", ctx.Err())
			continue
		}
		s.diagnoseEnvironment(ctx, name, &r)
	}
	return r
}

func validateDoctorConfig(cfg *config.ProjectConfig) error {
	invalid := func() error { return apperr.New(apperr.CodeInvalidArgument, "invalid workspace configuration", nil) }
	if !cfg.HasWorkspaceID() {
		return invalid()
	}
	if digest.Digest(cfg.ControlGenesis).Validate() != nil {
		return invalid()
	}
	return nil
}

func (a *App) diagnoseAuth(ctx context.Context, cfg *config.ProjectConfig, r *DoctorReport, validate func(context.Context, string) error) {
	location := cfg.Storage
	if override := a.storageOverride(); override != "" {
		location = override
	}
	if !UsesGitHubLogin(location) {
		r.add(CheckGitHubAuth, "", CheckSkip, "GitHub login is only required for GHCR; storage checks validate the configured backend's read access.", nil)
		return
	}
	var token string
	var err error
	if a.TokenProvider != nil {
		token, _, err = a.TokenProvider.LoadToken()
	}
	if err != nil || token == "" {
		r.add(CheckGitHubAuth, "", CheckFail, "GitHub credentials are unavailable; run enbu auth login.", apperr.New(apperr.CodeNotAuthenticated, "GitHub credentials unavailable", nil))
		return
	}
	authCtx, cancel := clock.WithTimeout(ctx, a.clock(), 10*time.Second)
	defer cancel()
	if err := validate(authCtx, token); err != nil {
		r.add(CheckGitHubAuth, "", CheckFail, "GitHub could not validate the token; check connectivity or sign in again.", err)
		return
	}
	r.add(CheckGitHubAuth, "", CheckOK, "GitHub accepted the token.", nil)
}

func (a *App) diagnoseDevice(ctx context.Context, s *session, r *DoctorReport) {
	if a.Identities == nil {
		r.add(CheckMembership, "", CheckFail, "No identity store is configured.", apperr.New(apperr.CodeNotInitialized, "no identity store", nil))
		return
	}
	d, err := loadDevice(ctx, a.Identities, s.workspace)
	if err != nil {
		r.add(CheckMembership, "", CheckFail, "The saved keys cannot be loaded; run enbu init if this device has not joined.", err)
		return
	}
	s.signer = d.Signer
	principal, ok := s.head.Principal(s.self())
	if !ok {
		_ = d.Identity.Close()
		r.add(CheckMembership, "", CheckFail, "This device is not an approved member.", apperr.New(apperr.CodeNotMember, "device is not approved", nil))
		return
	}
	r.add(CheckMembership, "", CheckOK, "The signing key belongs to an approved member.", nil)
	if d.Identity.Recipient().String() != principal.Recipient {
		_ = d.Identity.Close()
		r.add(CheckEncryptionKey, "", CheckFail, "The saved encryption identity does not match this device's approved recipient.", apperr.New(apperr.CodeNotInitialized, "approved encryption identity is unavailable", nil))
		return
	}
	s.id = d.Identity
	r.add(CheckEncryptionKey, "", CheckOK, "The saved encryption identity matches this device's approved recipient.", nil)
}

func (s *session) diagnoseEnvironment(ctx context.Context, name string, r *DoctorReport) {
	resource := s.resource(name)
	sv, err := s.loadResource(ctx, resource)
	if apperr.Is(err, apperr.CodeArtifactNotFound) || errors.Is(err, storage.ErrNotFound) {
		accepted, cpErr := s.cps.State(resource)
		if cpErr != nil {
			r.add(CheckHistory, name, CheckFail, "Cannot read the local history checkpoint.", cpErr)
		} else if len(accepted) > 0 {
			r.add(CheckHistory, name, CheckFail, "Previously accepted history is missing from storage.", wspError(wsp.ErrRollback))
		} else {
			r.add(CheckHistory, name, CheckSkip, "This environment has no revisions yet.", nil)
		}
		return
	}
	if err != nil {
		r.add(CheckHistory, name, CheckFail, "History signature, ancestry or checkpoint verification failed.", err)
		return
	}
	if len(sv.MissingParents()) > 0 {
		r.add(CheckHistory, name, CheckFail, "History has missing ancestors without a compaction record.", wspError(wsp.ErrRollback))
		return
	}
	// Read every retained ciphertext to detect missing or corrupted old blobs too.
	revs := make([]digest.Digest, 0, len(sv.States))
	for rev := range sv.States {
		revs = append(revs, rev)
	}
	slices.Sort(revs)
	for _, rev := range revs {
		if _, err := wsp.ReadCiphertext(ctx, s.store, sv.States[rev]); err != nil {
			r.add(CheckHistory, name, CheckFail, "A retained ciphertext is missing or corrupt.", wspError(err))
			return
		}
	}
	r.add(CheckHistory, name, CheckOK, "Retained signatures, ciphertext digests and rollback checkpoints are valid.", nil)
	if s.id == nil {
		r.add(CheckDecrypt, name, CheckSkip, "Decryption and conflict checks require this device's approved identity.", nil)
		return
	}
	read, err := s.mergeResource(ctx, resource, sv, nil)
	if err != nil {
		r.add(CheckDecrypt, name, CheckFail, "Current revisions cannot be decrypted or merged with this device's identity.", err)
		return
	}
	r.add(CheckDecrypt, name, CheckOK, "Current revisions decrypt successfully.", nil)
	if len(read.conflicts) > 0 {
		r.add(CheckConflicts, name, CheckFail, "Concurrent edits conflict; run enbu resolve.", apperr.New(apperr.CodeEditConflict, "secret conflict", nil))
	} else {
		r.add(CheckConflicts, name, CheckOK, "No unresolved secret conflicts.", nil)
	}
}
