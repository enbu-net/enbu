package perf

import (
	"io"
	"log"
	"net/http/httptest"
	"os"
	"testing"

	"github.com/enbu-net/enbu/pkg/storage"
	"github.com/enbu-net/enbu/pkg/storage/oci"
	"github.com/google/go-containerregistry/pkg/registry"
	"oras.land/oras-go/v2/registry/remote/auth"
)

// networkProfile reads ENBU_PERF_NETWORK (home, mobile or office).
func networkProfile(t *testing.T) profile {
	t.Helper()
	name := os.Getenv("ENBU_PERF_NETWORK")
	if name == "" {
		name = "home"
	}
	p, ok := profiles[name]
	if !ok {
		t.Fatalf("ENBU_PERF_NETWORK=%q is none of home, mobile, office", name)
	}
	return p
}

// registryOverLink serves an in-memory OCI registry over TLS and opens it
// with enbu's OCI client through a link with the given network, so every
// manifest, blob and tag request is counted as the real client makes it.
func registryOverLink(t *testing.T, net profile) (storage.Store, *link) {
	t.Helper()
	server := httptest.NewTLSServer(registry.New(registry.Logger(log.New(io.Discard, "", 0))))
	t.Cleanup(server.Close)
	host := server.Listener.Addr().String()
	l := &link{next: server.Client().Transport, net: net, sleep: os.Getenv("ENBU_PERF_SLEEP") != ""}
	if os.Getenv("ENBU_PERF_TRACE") != "" {
		l.trace = func(method, path string) { t.Logf("%s %s", method, path) }
	}
	store, err := oci.NewGHCR(host+"/perf/workspace", auth.StaticCredential(host, auth.EmptyCredential), nil, l)
	if err != nil {
		t.Fatal(err)
	}
	return store, l
}
