package app

import (
	"context"
	"errors"
	"net/http"
	"path/filepath"
	"regexp"
	"strings"

	"oras.land/oras-go/v2/registry/remote/errcode"

	"github.com/enbu-net/enbu/pkg/apperr"
	"github.com/enbu-net/enbu/pkg/storage"
	"github.com/enbu-net/enbu/pkg/storage/oci"
)

// withGHCRAccess turns GHCR's refusal into a message that says whom to ask.
// GHCR creates a package private to whoever pushed first, so a teammate's
// first join request is refused until an admin gives their GitHub account
// access. It only rewords the refusal: storage access never grants
// membership. Other references keep their store unchanged.
func withGHCRAccess(store storage.Store, ref string) storage.Store {
	owner, pkg, ok := oci.GHCRPackage(ref)
	if !ok {
		return store
	}
	return storage.MapErrors(store, func(err error) error {
		var response *errcode.ErrorResponse
		if errors.As(err, &response) && response.StatusCode == http.StatusForbidden {
			return apperr.Wrap(apperr.CodeGHCRAccessDenied, "ghcr.io refused this GitHub account", err, apperr.Params{"owner": owner, "package": pkg})
		}
		return err
	})
}

func (a *App) DefaultStorageURL(ctx context.Context) (_ string, err error) {
	defer normalizeError(&err)
	owner, repo, repoErr := a.loadRepo(ctx)
	if repoErr != nil && ctx.Err() != nil {
		// Without this, a cancelled look at the remote would found the
		// workspace under the account instead.
		return "", ctx.Err()
	}
	path := strings.ToLower(owner) + "/" + strings.ToLower(repo) + "-enbu"
	if repoErr == nil && ociRepositoryName.MatchString(path) {
		return ghcrStorageURL(path), nil
	}
	_, username, tokenErr := a.loadToken()
	if apperr.Is(tokenErr, apperr.CodeNotAuthenticated) {
		return "", apperr.Wrap(apperr.CodeNotAuthenticated, "sign in to use GHCR or pass --storage", tokenErr, nil)
	}
	if tokenErr != nil {
		return "", tokenErr
	}
	dir, err := filepath.Abs(a.RepositoryDir)
	if err != nil {
		return "", err
	}
	name := strings.Trim(ghcrFolderSeparator.ReplaceAllString(strings.ToLower(filepath.Base(dir)), "-"), "-")
	if name == "" {
		name = "workspace"
	}
	path = strings.ToLower(username) + "/" + name + "-enbu"
	if username == "" || !ociRepositoryName.MatchString(path) {
		return "", apperr.New(apperr.CodeInvalidArgument, "no valid GHCR account available; sign in or pass --storage", nil)
	}
	return ghcrStorageURL(path), nil
}

// ghcrFolderSeparator is what a folder name may not keep in a package name.
var ghcrFolderSeparator = regexp.MustCompile(`[^a-z0-9]+`)

// ociRepositoryName is the OCI distribution spec's repository name grammar.
var ociRepositoryName = regexp.MustCompile(`^[a-z0-9]+((\.|_|__|-+)[a-z0-9]+)*(/[a-z0-9]+((\.|_|__|-+)[a-z0-9]+)*)*$`)
