package oci

import (
	"context"
	"errors"
	"fmt"
	"net/http"

	"github.com/enbu-net/enbu/pkg/storage"
	"oras.land/oras-go/v2/registry/remote"
	"oras.land/oras-go/v2/registry/remote/auth"
	"oras.land/oras-go/v2/registry/remote/credentials"
	"oras.land/oras-go/v2/registry/remote/retry"
)

// ErrInvalidRepository reports a reference that does not name one OCI
// repository: a registry host and a repository path, without a tag or digest.
var ErrInvalidRepository = errors.New("storage OCI URL must name a repository")

// New publishes each revision as one OCI manifest under a unique tag. No
// Referrers `subject` is set: GHCR has no native Referrers support and the
// specification would then require updating a racy fallback index. Without an explicit credential, plain HTTP stays anonymous.
func New(ref string, credential auth.CredentialFunc, plainHTTP bool) (storage.Store, error) {
	s, err := newOCI(ref, credential, plainHTTP, nil)
	if err != nil {
		return nil, err
	}
	return s.graph(), nil
}

// NewGHCR is NewOCI for ghcr.io, which also deletes revisions through the
// GitHub Packages API with token. Registry requests go through transport, or
// http.DefaultTransport when it is nil.
func NewGHCR(ref string, credential auth.CredentialFunc, token func() (string, error), transport http.RoundTripper) (storage.Store, error) {
	s, err := newOCI(ref, credential, false, transport)
	if err != nil {
		return nil, err
	}
	s.packages, _ = GHCRPackagesFor(ref, token)
	return s.graph(), nil
}

func newOCI(ref string, credential auth.CredentialFunc, plainHTTP bool, transport http.RoundTripper) (ociStore, error) {
	r, err := remote.NewRepository(ref)
	if err != nil {
		return ociStore{}, fmt.Errorf("%w: %w", ErrInvalidRepository, err)
	}
	if r.Reference.Reference != "" {
		return ociStore{}, fmt.Errorf("%w: it has a tag or digest", ErrInvalidRepository)
	}
	if credential == nil && !plainHTTP {
		store, err := credentials.NewStoreFromDocker(credentials.StoreOptions{})
		if err != nil {
			return ociStore{}, err
		}
		credential = credentials.Credential(store)
	}
	if credential == nil {
		// A repository-shared plain_http option must not make ambient Docker
		// credentials cross an unauthenticated transport. Plaintext registries
		// remain available anonymously, or with a credential explicitly supplied
		// by a caller that owns that local policy decision.
		credential = anonymousCredential
	}
	// Each store keeps its own connections, so closing another client's idle
	// connections (httptest.Server.Close does it to the default transport)
	// never breaks a request in flight here. A transport the caller gave (the
	// simulation routes requests) is used as it is.
	if transport == nil {
		transport = http.DefaultTransport
		if t, ok := transport.(*http.Transport); ok {
			transport = t.Clone()
		}
	}
	r.Client = &auth.Client{Client: &http.Client{Transport: retry.NewTransport(transport)}, Credential: credential, Cache: auth.NewCache()}
	r.PlainHTTP = plainHTTP
	r.TagListPageSize = tagListPageSize
	r.TagListMaxPages = tagListMaxPages
	return ociStore{repo: r}, nil
}

func anonymousCredential(context.Context, string) (auth.Credential, error) {
	return auth.EmptyCredential, nil
}
