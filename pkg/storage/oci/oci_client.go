package oci

import (
	"errors"
	"net/http"

	"github.com/enbu-net/enbu/pkg/storage"
	"oras.land/oras-go/v2/registry/remote"
	"oras.land/oras-go/v2/registry/remote/auth"
	"oras.land/oras-go/v2/registry/remote/credentials"
	"oras.land/oras-go/v2/registry/remote/retry"
)

// NewOCI publishes each revision as one OCI manifest under a unique tag. No
// Referrers `subject` is set: GHCR has no native Referrers support and the
// specification would then require updating a racy fallback index.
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
		return ociStore{}, err
	}
	if r.Reference.Reference != "" {
		return ociStore{}, errors.New("storage OCI URL must identify a repository without a tag or digest")
	}
	if credential == nil {
		store, err := credentials.NewStoreFromDocker(credentials.StoreOptions{})
		if err != nil {
			return ociStore{}, err
		}
		credential = credentials.Credential(store)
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
	return ociStore{repo: r}, nil
}
