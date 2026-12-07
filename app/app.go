package app

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"path/filepath"
	"strings"

	"github.com/enbu-net/enbu/pkg/apperr"
	"github.com/enbu-net/enbu/pkg/wsp"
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
	// Memory keeps what operations read from the data directory for the
	// next ones. Nil keeps nothing.
	Memory *Memory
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
	// Compactions caps the compaction records of one environment a
	// compaction may leave in the Control (wsp.MaxCompactions, its most).
	Compactions int
	// Protocol bounds what one load of the Control, an environment's
	// revisions or its key bundles reads.
	Protocol wsp.Limits
	// ResourceHeads caps the concurrent trusted heads merged for one
	// environment (16, never above wsp.MaxParents). The byte limits bound the
	// ciphertext, plaintext and estimated retained/working allocations of one
	// merge (16 MiB, 16 MiB and 64 MiB).
	ResourceHeads, ResourceCiphertextBytes, ResourcePlaintextBytes, ResourceAllocationBytes int
}

func (l Limits) joinRequests() int { return orDefault(l.JoinRequests, 256) }

func (l Limits) examinedScopes() int { return orDefault(l.ExaminedScopes, 256) }

func (l Limits) compactions() int {
	return min(orDefault(l.Compactions, wsp.MaxCompactions), wsp.MaxCompactions)
}

func (l Limits) resourceHeads() int {
	return min(orDefault(l.ResourceHeads, 16), wsp.MaxParents)
}

func (l Limits) resourceCiphertextBytes() int {
	return orDefault(l.ResourceCiphertextBytes, 16<<20)
}

func (l Limits) resourcePlaintextBytes() int {
	return orDefault(l.ResourcePlaintextBytes, 16<<20)
}

func (l Limits) resourceAllocationBytes() int {
	return orDefault(l.ResourceAllocationBytes, 64<<20)
}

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

// ForRepository returns a copy of a that works in the repository at dir.
func (a *App) ForRepository(dir string) *App {
	c := *a
	c.RepositoryDir = dir
	return &c
}

// loadProject reads enbu.toml and the environment this user switched to.
func (a *App) loadProject() (*config.ProjectConfig, error) {
	cfg, err := config.LoadProjectFrom(a.RepositoryDir)
	if err != nil {
		return nil, err
	}
	if cfg.HasWorkspaceID() {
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
	if !cfg.HasWorkspaceID() {
		return "", apperr.New(apperr.CodeNotInitialized, "invalid or missing workspace ID (run enbu init)", nil)
	}
	return cfg.WorkspaceID, nil
}

func (a *App) openStorage(cfg *config.ProjectConfig) (storage.Store, error) {
	storageURL := cfg.Storage
	if override := a.storageOverride(); override != "" {
		storageURL = override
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
	if loc, err := parseStorageURL(storageURL); err == nil && loc.isGHCR() {
		store = withGHCRAccess(store, loc.ref())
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
	case schemeOCI:
		// ghcr.io uses enbu's GitHub login; any other registry uses the Docker
		// credential configuration.
		credential := a.ociCredential(loc.Host)
		if loc.isGHCR() {
			// Deleting needs the GitHub Packages API, which the same token can reach.
			return storage.NewGHCR(loc.ref(), credential, func() (string, error) {
				token, _, err := a.TokenProvider.LoadToken()
				return token, err
			}, a.httpTransport())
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
	if registry != storage.GHCRHost {
		return nil
	}
	return func(_ context.Context, host string) (auth.Credential, error) {
		if host != storage.GHCRHost {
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

func (a *App) workspaceStorage(cfg *config.ProjectConfig) (storage.Store, error) {
	if !cfg.HasWorkspaceID() {
		return nil, apperr.New(apperr.CodeNotInitialized, "workspace ID missing or invalid", nil)
	}
	store, err := a.openStorage(cfg)
	if err != nil {
		return nil, err
	}
	return a.headCache(store), nil
}

// headCache caches store's heads in this device's cache directory, mirrored
// in a.Memory.
func (a *App) headCache(store storage.Store) storage.Store {
	return storage.WithHeadCache(store, filepath.Join(a.CacheDir(), headCacheDir), a.Memory.headMemory())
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
		return apperr.Wrap(apperr.CodeInvalidArgument, msgCannotDelete, err, nil)
	case errors.As(err, &response) && response.StatusCode == http.StatusForbidden:
		return apperr.Wrap(apperr.CodeAccessDenied, "storage access was denied", err, nil)
	default:
		return err
	}
}

func (a *App) emitStepProgress(op Operation, step Step, status StepStatus) {
	if a.Events != nil {
		a.Events.OnStepProgress(ProgressStep{
			Op:     op,
			Step:   step,
			Status: status,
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
		Memory:        NewMemory(),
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
}

func (d *defaultRepoDetector) LoadRepo(ctx context.Context, dir string) (string, string, error) {
	if dir == "" {
		dir = "."
	}
	repository, err := d.git.Inspect(ctx, dir)
	if err != nil {
		return "", "", err
	}
	if !repository.HasRemote {
		return "", "", errors.New("git remote not found")
	}
	return config.ParseGitHubRemote(repository.OriginURL)
}
