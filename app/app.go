package app

import (
	"context"
	"errors"
	"net/url"
	"strings"

	"github.com/enbu-net/enbu/pkg/apperr"
	"github.com/enbu-net/enbu/pkg/storage/oci"
	"github.com/enbu-net/enbu/pkg/storage/s3"
	"oras.land/oras-go/v2/registry/remote/auth"

	enbuauth "github.com/enbu-net/enbu/pkg/auth"
	"github.com/enbu-net/enbu/pkg/clock"
	"github.com/enbu-net/enbu/pkg/config"
	"github.com/enbu-net/enbu/pkg/identity"
	gitprovider "github.com/enbu-net/enbu/pkg/provider/git"
	"github.com/enbu-net/enbu/pkg/storage"
	"github.com/enbu-net/enbu/pkg/winbridge"
)

type App struct {
	// Runtime supplies per-instance external dependencies. Zero fields use
	// the production ones.
	Runtime Runtime

	Storage storage.Store
	// Accounts are the GitHub accounts this user signed in with.
	Accounts      enbuauth.Accounts
	TokenProvider TokenProvider
	Identities    IdentityStore
	RepoDetector  RepoDetector
	Git           gitprovider.Client
	RepositoryDir string
	// DataDir holds what this user keeps on this device: the local state,
	// the rollback checkpoints, the cache, the identities' metadata and the
	// GitHub account in use. Production passes config.DataDir.
	DataDir string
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

// ForRepository returns a copy of a that works in the repository at dir.
func (a *App) ForRepository(dir string) *App {
	c := *a
	c.RepositoryDir = dir
	return &c
}

func (a *App) openStorage(storageURL string) (storage.Store, error) {
	if override := a.storageOverride(); override != "" {
		storageURL = override
	}
	store := a.Storage
	if store == nil {
		loc, err := parseStorageURL(storageURL)
		if err != nil {
			return nil, err
		}
		if a.Runtime.OpenStorage != nil {
			store, err = a.Runtime.OpenStorage(storageURL)
		} else {
			store, err = a.openBackend(loc)
		}
		if err != nil {
			return nil, err
		}
	}
	// What an earlier operation listed must not answer this one, also when
	// a.Storage is one store for all of them.
	store = storage.Operation(store)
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
		client, err := s3.NewClient(loc.Endpoint, loc.Region, loc.PathStyle)
		if err != nil {
			return nil, apperr.Wrap(apperr.CodeInvalidArgument, "invalid S3 configuration", err, nil)
		}
		return s3.New(client, loc.Host, strings.Trim(loc.Path, "/")), nil
	case schemeOCI:
		// ghcr.io uses enbu's GitHub login; any other registry uses the Docker
		// credential configuration over HTTPS and stays anonymous over plain HTTP.
		credential := a.ociCredential(loc.Host)
		if loc.isGHCR() {
			store, err := oci.NewGHCR(loc.ref(), credential, a.ghcrDeleteToken, a.httpTransport())
			return store, invalidOCIRepository(err)
		}
		store, err := oci.New(loc.ref(), credential, loc.PlainHTTP)
		return store, invalidOCIRepository(err)
	default:
		return nil, apperr.New(apperr.CodeInvalidArgument, "storage must be specified with oci:// or s3://", nil)
	}
}

// ghcrDeleteToken is called only by the Packages API, not by OCI. An
// embedding caller may already supply its own authorized credential.
func (a *App) ghcrDeleteToken() (string, error) {
	if a.Runtime.GHCRDeleteToken != nil {
		return a.Runtime.GHCRDeleteToken()
	}
	token, _, err := a.loadToken()
	return token, err
}

// invalidOCIRepository reports a storage URL that names no OCI repository (an
// invalid registry or repository name, or one with a tag or digest) as the
// URL's mistake, which the person can fix, not as an unexpected failure.
func invalidOCIRepository(err error) error {
	if errors.Is(err, oci.ErrInvalidRepository) {
		return apperr.Wrap(apperr.CodeStorageURLInvalid, "", err, nil)
	}
	return err
}

// ociCredential is the credential for an OCI registry host: enbu's GitHub
// login for ghcr.io, or nil, which makes the OCI store read the Docker
// credential configuration over HTTPS and stay anonymous over plain HTTP.
func (a *App) ociCredential(registry string) auth.CredentialFunc {
	if registry != oci.GHCRHost {
		return nil
	}
	return func(_ context.Context, host string) (auth.Credential, error) {
		if host != oci.GHCRHost {
			return auth.EmptyCredential, nil
		}
		token, username, err := a.loadToken()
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

// New wires the production dependencies around dataDir (DataDir). getenv
// reads the process environment (os.Getenv); nil sets nothing, so a test
// sees none of the variables of the process running it.
func New(c clock.Clock, dataDir string, getenv func(string) string) *App {
	if getenv == nil {
		getenv = func(string) string { return "" }
	}
	gitClient := gitprovider.NewClient()
	accounts := enbuauth.Accounts{DataDir: dataDir, Store: enbuauth.SystemCredentials(getenv)}
	return &App{
		Accounts:      accounts,
		TokenProvider: accountToken(accounts),
		Runtime:       Runtime{Clock: c},
		Identities:    identityStore(c, dataDir, getenv("ENBU_IDENTITY_BACKEND")),
		RepoDetector:  gitHubRepo(gitClient),
		Git:           gitClient,
		DataDir:       dataDir,
	}
}

// identityStore keeps keys in this OS, or inside WSL in Windows: WSL never
// uses the Linux keystore, so its keys get the Windows TPM and Hello.
func identityStore(c clock.Clock, dataDir, mode string) IdentityStore {
	if winbridge.InWSL() {
		return winbridge.Shared()
	}
	return identity.New(c, dataDir, mode)
}

// errSignedOut is what loadToken returns without a TokenProvider.
var errSignedOut = apperr.New(apperr.CodeNotAuthenticated, "not signed in to GitHub", nil)

// loadToken returns the access token and login of the GitHub account in use.
func (a *App) loadToken() (token, username string, err error) {
	if a.TokenProvider == nil {
		return "", "", errSignedOut
	}
	return a.TokenProvider()
}

// loadRepo returns the GitHub owner and repository of the Git repository at
// the workspace folder.
func (a *App) loadRepo(ctx context.Context) (owner, repo string, err error) {
	if a.RepoDetector == nil {
		return "", "", errors.New("no git repository detector")
	}
	return a.RepoDetector(ctx, a.RepositoryDir)
}

// accountToken is the saved GitHub account in use (or GITHUB_TOKEN).
func accountToken(accounts enbuauth.Accounts) TokenProvider {
	return func() (string, string, error) {
		token, err := accounts.Load()
		if err != nil {
			return "", "", err
		}
		return token.AccessToken, token.Username, nil
	}
}

// gitHubRepo reads the GitHub owner and repository from the origin remote.
func gitHubRepo(git gitprovider.Client) RepoDetector {
	return func(ctx context.Context, dir string) (string, string, error) {
		if dir == "" {
			dir = "."
		}
		repository, err := git.Inspect(ctx, dir)
		if err != nil {
			return "", "", err
		}
		if !repository.HasRemote {
			return "", "", errors.New("git remote not found")
		}
		return config.ParseGitHubRemote(repository.OriginURL)
	}
}
