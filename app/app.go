package app

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"path/filepath"
	"strings"
	"uuid"

	"github.com/enbu-net/enbu/pkg/apperr"
	"oras.land/oras-go/v2/registry/remote/auth"
	"oras.land/oras-go/v2/registry/remote/errcode"

	enbuauth "github.com/enbu-net/enbu/pkg/auth"
	"github.com/enbu-net/enbu/pkg/clock"
	"github.com/enbu-net/enbu/pkg/config"
	"github.com/enbu-net/enbu/pkg/identity"
	gitprovider "github.com/enbu-net/enbu/pkg/provider/git"
	"github.com/enbu-net/enbu/pkg/storage"
	"github.com/enbu-net/enbu/pkg/winbridge"
)

type App struct {
	// Runtime supplies per-instance external dependencies. Nil uses production defaults.
	Runtime *Runtime

	Storage       storage.Store
	StorageURL    string
	TokenProvider TokenProvider
	Identities    IdentityStore
	RepoDetector  RepoDetector
	Git           gitprovider.Client
	Events        EventHandler
	RepositoryDir string
	// DataDir holds what this user keeps on this device: the local state,
	// the rollback checkpoints, the cache, the identities' metadata and the
	// GitHub account in use. Production passes config.DataDir.
	DataDir string
	// Limits bound the work storage can make this device do. Zero fields
	// use the defaults; a negative one allows nothing.
	Limits Limits
}

// Limits bound the work anyone able to write to storage can make an
// operation do.
type Limits struct {
	// JoinRequests caps the distinct pending join requests listed (256).
	JoinRequests int
	// ExaminedScopes caps the scopes missing from enbu.toml examined for an
	// environment, trusted or not (256): examining one lists and fetches
	// revisions, and anyone able to write to storage can create scopes.
	ExaminedScopes int
}

func (l Limits) joinRequests() int { return orDefault(l.JoinRequests, 256) }

func (l Limits) examinedScopes() int { return orDefault(l.ExaminedScopes, 256) }

func orDefault(n, def int) int {
	switch {
	case n < 0:
		return 0
	case n == 0:
		return def
	default:
		return n
	}
}

// dataDir is DataDir. An App without one is a programming error: falling
// back to a process-wide directory would let two Apps share trust pins and
// checkpoints.
func (a *App) dataDir() string {
	if a.DataDir == "" {
		panic("app: App.DataDir is empty") //nolint:forbidigo // a programming mistake every test catches; no caller can recover from it.
	}
	return a.DataDir
}

// CacheDir holds what this device keeps to avoid fetching again: heads of
// stored revisions and the history index. Nothing in it is trusted or secret.
func (a *App) CacheDir() string { return filepath.Join(a.dataDir(), "cache") }

// CheckpointDir holds the local rollback checkpoints and the trust pins.
func (a *App) CheckpointDir() string { return filepath.Join(a.dataDir(), "checkpoints") }

// LocalStateDir holds the per-user local state (config.LoadLocalStateFrom).
func (a *App) LocalStateDir() string { return a.dataDir() }

func (a *App) SetRepositoryDir(dir string) {
	a.RepositoryDir = dir
	if detector, ok := a.RepoDetector.(*defaultRepoDetector); ok {
		detector.dir = dir
	}
}

// loadProject reads enbu.toml and the environment this user switched to.
func (a *App) loadProject() (*config.ProjectConfig, error) {
	cfg, err := config.LoadProjectFrom(a.RepositoryDir)
	if err != nil {
		return nil, err
	}
	if _, perr := uuid.Parse(cfg.WorkspaceID); perr == nil {
		// A broken local state must not silently send commands to the team default.
		local, err := a.loadLocalState(cfg.WorkspaceID)
		if err != nil {
			return nil, err
		}
		cfg.Current = local.Current
	}
	return cfg, nil
}

func (a *App) saveProject(cfg *config.ProjectConfig) error {
	return config.SaveProjectTo(filepath.Dir(a.projectPath()), cfg)
}

func (a *App) loadLocal() (*config.LocalConfig, error) {
	id, err := a.WorkspaceID()
	if err != nil {
		return nil, err
	}
	return a.loadLocalState(id)
}
func (a *App) WorkspaceID() (id string, err error) {
	defer apperr.NormalizeInto(&err)
	cfg, err := a.loadProject()
	if err != nil {
		return "", err
	}
	if _, err := uuid.Parse(cfg.WorkspaceID); err != nil {
		return "", apperr.New(apperr.CodeNotInitialized, "invalid or missing workspace ID (run enbu init)", nil)
	}
	return cfg.WorkspaceID, nil
}

func (a *App) openStorage(ctx context.Context, cfg *config.ProjectConfig) (storage.Store, error) {
	storageURL := cfg.Storage
	if a.StorageURL != "" {
		storageURL = a.StorageURL
	}
	store := a.Storage
	if store == nil {
		loc, err := parseStorageURL(storageURL)
		if err != nil {
			return nil, err
		}
		if a.Runtime != nil && a.Runtime.OpenStorage != nil {
			store, err = a.Runtime.OpenStorage(storageURL)
		} else {
			store, err = a.openBackend(loc)
		}
		if err != nil {
			return nil, err
		}
	}
	if ref, ok := strings.CutPrefix(storageURL, "oci://"); ok {
		ref, _, _ = strings.Cut(ref, "?")
		store = withGHCRAccess(store, ref)
	}
	return store, nil
}

func (a *App) openBackend(loc storageLocation) (storage.Store, error) {
	switch loc.Scheme {
	case "local":
		return openLocalStorage(&url.URL{Scheme: loc.Scheme, Host: loc.Host, Path: loc.Path})
	case "s3":
		if loc.Host == "" {
			return nil, apperr.New(apperr.CodeInvalidArgument, "S3 storage requires a bucket", nil)
		}
		client, err := storage.NewS3Client(loc.Endpoint, loc.Region, loc.PathStyle)
		if err != nil {
			return nil, apperr.Wrap(apperr.CodeInvalidArgument, "invalid S3 configuration", err, nil)
		}
		return storage.NewS3(client, loc.Host, strings.Trim(loc.Path, "/")), nil
	case "oci":
		// ghcr.io uses enbu's GitHub login; any other registry uses the Docker
		// credential configuration.
		credential := a.ociCredential(loc.Host)
		if loc.Host == "ghcr.io" {
			// Deleting needs the GitHub Packages API, which the same token can reach.
			return storage.NewGHCR(loc.ref(), credential, func() (string, error) {
				token, _, err := a.TokenProvider.LoadToken()
				return token, err
			})
		}
		return storage.NewOCI(loc.ref(), credential, loc.PlainHTTP)
	default:
		return nil, apperr.New(apperr.CodeInvalidArgument, "storage must be specified with oci:// or s3://", nil)
	}
}

// ociCredential is the credential for an OCI registry host: enbu's GitHub
// login for ghcr.io, or nil, which makes the OCI store read the Docker
// credential configuration.
func (a *App) ociCredential(registry string) auth.CredentialFunc {
	if registry != "ghcr.io" {
		return nil
	}
	return func(_ context.Context, host string) (auth.Credential, error) {
		if host != "ghcr.io" {
			return auth.EmptyCredential, nil
		}
		if a.TokenProvider == nil {
			return auth.EmptyCredential, apperr.New(apperr.CodeNotAuthenticated, "GitHub credentials unavailable", nil)
		}
		token, username, err := a.TokenProvider.LoadToken()
		if err != nil {
			switch apperr.CodeOf(err) {
			case apperr.CodeAuthTPMAccessDenied, apperr.CodeAuthTPMRecovery, apperr.CodeAuthBackendConflict, apperr.CodeKeyringLocked, apperr.CodeUnavailable:
				return auth.EmptyCredential, err
			}
			return auth.EmptyCredential, apperr.Wrap(apperr.CodeNotAuthenticated, "ghcr.io storage uses enbu's GitHub login; run 'enbu auth login'", err, nil)
		}
		return auth.Credential{Username: username, Password: token}, nil
	}
}

func (a *App) workspaceStorage(ctx context.Context, cfg *config.ProjectConfig) (storage.Store, error) {
	if _, err := uuid.Parse(cfg.WorkspaceID); err != nil {
		return nil, apperr.New(apperr.CodeNotInitialized, "workspace ID missing or invalid", nil)
	}
	store, err := a.openStorage(ctx, cfg)
	if err != nil {
		return nil, err
	}
	return storage.WithHeadCache(store, filepath.Join(a.CacheDir(), "heads")), nil
}

func storageError(err error) error {
	var response *errcode.ErrorResponse
	switch {
	case apperr.Is(err, apperr.CodeGHCRAccessDenied):
		return err
	case errors.Is(err, storage.ErrNotFound):
		return apperr.Wrap(apperr.CodeArtifactNotFound, "storage object not found", err, nil)
	case errors.Is(err, storage.ErrCorrupt):
		return apperr.Wrap(apperr.CodeUntrusted, "stored data does not match its name", err, nil)
	case errors.Is(err, storage.ErrUnsupported):
		return apperr.Wrap(apperr.CodeInvalidArgument, "this storage cannot delete stored revisions", err, nil)
	case errors.As(err, &response) && response.StatusCode == http.StatusForbidden:
		return apperr.Wrap(apperr.CodeAccessDenied, "storage access was denied", err, nil)
	default:
		return err
	}
}

func (a *App) emit(msg string) {
	if a.Events != nil {
		a.Events.OnProgress(msg)
	}
}

func (a *App) emitRetry(attempt, max int) {
	if a.Events != nil {
		a.Events.OnConflictRetry(attempt, max)
	}
}

func (a *App) emitStepProgress(op writeOp, step progressStep, status progressStatus) {
	if a.Events != nil {
		a.Events.OnStepProgress(ProgressStep{
			Op:     string(op),
			Step:   string(step),
			Status: string(status),
		})
	}
}

// New wires the production dependencies around dataDir (DataDir).
func New(c clock.Clock, dataDir string) *App {
	gitClient := gitprovider.NewClient()
	return &App{
		TokenProvider: &defaultTokenProvider{accounts: enbuauth.Accounts{DataDir: dataDir}},
		Runtime:       &Runtime{Clock: c},
		Identities:    identityStore(c, dataDir),
		RepoDetector:  &defaultRepoDetector{git: gitClient},
		Git:           gitClient,
		DataDir:       dataDir,
	}
}

// identityStore keeps keys in this OS, or inside WSL in Windows: WSL never
// uses the Linux keystore, so its keys get the Windows TPM and Hello.
func identityStore(c clock.Clock, dataDir string) IdentityStore {
	if winbridge.InWSL() {
		return winbridge.Shared()
	}
	return identity.New(c, dataDir)
}

type defaultTokenProvider struct {
	accounts enbuauth.Accounts
}

func (d *defaultTokenProvider) LoadToken() (string, string, error) {
	token, err := d.accounts.Load()
	if err != nil {
		return "", "", err
	}
	return token.AccessToken, token.Username, nil
}

type defaultRepoDetector struct {
	git gitprovider.Client
	dir string
}

func (d *defaultRepoDetector) LoadRepo() (string, string, error) {
	dir := d.dir
	if dir == "" {
		dir = "."
	}
	repository, err := d.git.Inspect(context.Background(), dir)
	if err != nil {
		return "", "", err
	}
	if !repository.HasRemote {
		return "", "", fmt.Errorf("git remote not found")
	}
	return config.ParseGitHubRemote(repository.OriginURL)
}
