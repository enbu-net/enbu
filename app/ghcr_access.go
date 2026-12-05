package app

import (
	"errors"
	"net/http"
	"net/url"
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

// ghcrSettingsURL is the GitHub page where the owner of a GHCR package gives
// people access to it: under the signed-in account when it owns the package,
// else under the organization that does.
func ghcrSettingsURL(owner, pkg, login string) string {
	kind := "orgs"
	if strings.EqualFold(owner, login) {
		kind = "users"
	}
	return "https://github.com/" + kind + "/" + url.PathEscape(owner) + "/packages/container/" + url.PathEscape(pkg) + "/settings"
}

// describeGHCRPackage names the package of storage on GHCR in result, with
// its settings page when the signed-in login tells a personal package from an
// organization's. Without a saved login (GITHUB_TOKEN, or none) the page is
// left out rather than guessed.
func (a *App) describeGHCRPackage(result *InitResult, storage string) {
	result.GHCROwner, result.GHCRPackage, _ = GHCRPackage(storage)
	if result.GHCRPackage == "" || a.TokenProvider == nil {
		return
	}
	if _, login, err := a.TokenProvider.LoadToken(); err == nil && login != "" {
		result.GHCRSettingsURL = ghcrSettingsURL(result.GHCROwner, result.GHCRPackage, login)
	}
}
