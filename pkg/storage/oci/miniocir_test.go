package oci

import (
	"bytes"
	"errors"
	"fmt"
	"net/http"
	"sync/atomic"
	"testing"
	"time"

	"github.com/enbu-net/enbu/pkg/storage"
	"github.com/enbu-net/miniocir"
	"github.com/enbu-net/miniocir/ghcr"
	"oras.land/oras-go/v2/registry/remote/auth"
)

// This exercises the OCI and REST paths together against a simulated GHCR.
// It does not establish how the hosted registry reclaims blobs.
func TestMiniocirGHCRPruneOnSecondPageKeepsSharedLayer(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	open, pageTwo := miniocirGHCR(t)
	chunk := miniocirObject(storage.ArtifactChunk, "shared fixture layer")
	old := miniocirObject(storage.ArtifactCommit, "old fixture")
	kept := miniocirObject(storage.ArtifactCommit, "kept fixture")
	for i := range 101 {
		writer := open()
		root := miniocirObject(storage.ArtifactCommit, fmt.Sprintf("filler fixture %d", i))
		switch i {
		case 0:
			root = old
		case 100:
			root = kept
		}
		if i == 0 || i == 100 {
			if err := writer.Publish(ctx, chunk); err != nil {
				t.Fatal(err)
			}
		}
		if err := writer.Publish(ctx, root); err != nil {
			t.Fatalf("publishing root %d: %v", i, err)
		}
	}
	if err := open().Delete(ctx, old.Kind, old.Rev); err != nil {
		t.Fatalf("removing the old package version: %v", err)
	}
	if got := pageTwo.Load(); got != 1 {
		t.Fatalf("second page requests = %d, want 1", got)
	}
	cold := open()
	if _, err := cold.FetchHead(ctx, old.Kind, old.Rev); !errors.Is(err, storage.ErrNotFound) {
		t.Fatalf("old root should be absent: %v", err)
	}
	for _, o := range []storage.Object{kept, chunk} {
		b, err := cold.FetchHead(ctx, o.Kind, o.Rev)
		if err != nil || !bytes.Equal(b, o.Head) {
			t.Fatalf("cold fetch of %s after prune: %q, %v", o.Kind, b, err)
		}
	}
}

func miniocirObject(kind storage.Kind, body string) storage.Object {
	raw := []byte(body)
	return storage.Object{Kind: kind, Head: raw, Rev: storage.Sum(raw)}
}

func miniocirGHCR(t *testing.T) (func() storage.Store, *atomic.Int32) {
	t.Helper()
	const (
		user         = "fixture"
		pkg          = "project-enbu"
		ref          = GHCRHost + "/" + user + "/" + pkg
		versionsPath = "/users/" + user + "/packages/container/" + pkg + "/versions"
	)
	provider := ghcr.New(ghcr.WithClock(func() time.Time {
		return time.Date(2026, time.January, 2, 0, 0, 0, 0, time.UTC)
	}))
	provider.AddUser(user)
	write, err := provider.AddToken(user, ghcr.WritePackages)
	if err != nil {
		t.Fatal(err)
	}
	prune, err := provider.AddToken(user, ghcr.ReadPackages, ghcr.DeletePackages)
	if err != nil {
		t.Fatal(err)
	}
	server := miniocir.RunT(t, miniocir.WithProvider(provider), miniocir.WithTLS())
	pageTwo := new(atomic.Int32)
	server.Faults().Add(miniocir.Fault{Match: func(r *http.Request) bool {
		if r.URL.Path == versionsPath && r.URL.Query().Get("page") == "2" {
			pageTwo.Add(1)
		}
		return false // Observe the request without changing the response.
	}})
	transport := server.Transport() // Both GHCR hosts are routed only to this local TLS server.
	api := &http.Client{Transport: transport, Timeout: 5 * time.Second}
	cred := auth.StaticCredential(GHCRHost, auth.Credential{Username: user, Password: write})
	return func() storage.Store {
		t.Helper()
		store, err := NewGHCR(ref, cred, func() (string, error) { return prune, nil }, transport)
		if err != nil {
			t.Fatal(err)
		}
		graph, ok := store.(*artifactGraph)
		if !ok || graph.packages == nil {
			t.Fatalf("NewGHCR(%q) returned %T without the expected GHCR Packages adapter", ref, store)
		}
		graph.packages.Client = api
		return store
	}, pageTwo
}
