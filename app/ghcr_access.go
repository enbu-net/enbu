package app

import (
	"errors"
	"net/http"

	"oras.land/oras-go/v2/registry/remote/errcode"

	"github.com/enbu-net/enbu/pkg/apperr"
	"github.com/enbu-net/enbu/pkg/storage"
)

// withGHCRAccess turns GHCR's refusal into a message that says whom to ask.
// GHCR creates a package private to whoever pushed first, so a teammate's
// first join request is refused until an admin gives their GitHub account
// access. It only rewords the refusal: storage access never grants
// membership. Other references keep their store unchanged.
func withGHCRAccess(store storage.Store, ref string) storage.Store {
	owner, pkg, ok := storage.GHCRPackage(ref)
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
