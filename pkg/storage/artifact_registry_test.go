package storage_test

import (
	"bytes"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/enbu-net/enbu/pkg/storage"
	"github.com/enbu-net/enbu/pkg/storage/oci"
	"github.com/google/go-containerregistry/pkg/registry"
	"oras.land/oras-go/v2/registry/remote/auth"
)

// Exercise a separate Distribution implementation on loopback. Tag deletion
// here is a provider operation. Plain OCI stores still report unsupported.
func TestArtifactDistributionRoundTrip(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	server := httptest.NewServer(registry.New())
	defer server.Close()
	open := func() storage.Store {
		t.Helper()
		backend, err := oci.New(server.Listener.Addr().String()+"/test/graph", auth.StaticCredential(server.Listener.Addr().String(), auth.EmptyCredential), true)
		if err != nil {
			t.Fatal(err)
		}
		return storage.ArtifactRepository(backend)
	}
	old, kept := graphObject(storage.ArtifactCommit, 1), graphObject(storage.ArtifactCommit, 2)
	for _, root := range []storage.Object{old, kept} {
		writer := open()
		for i := range 128 {
			if err := writer.Publish(ctx, graphObject(storage.ArtifactChunk, i)); err != nil {
				t.Fatal(err)
			}
		}
		if err := writer.Publish(ctx, root); err != nil {
			t.Fatal(err)
		}
	}
	checkDistributionRecord(t, open(), old, 2)
	retireDistributionTag(t, server, old)
	cold := open()
	checkDistributionRecord(t, cold, kept, 1)
	if _, err := cold.FetchHead(ctx, old.Kind, "", old.Rev); !errors.Is(err, storage.ErrNotFound) {
		t.Fatal("retired root visible", err)
	}
}

func checkDistributionRecord(t *testing.T, s storage.Store, root storage.Object, n int) {
	t.Helper()
	ctx := t.Context()
	ids, err := s.Discover(ctx, root.Kind, "")
	if err != nil || len(ids) != n {
		t.Fatal(ids, err)
	}
	chunks, err := s.Discover(ctx, storage.ArtifactChunk, "")
	if err != nil || len(chunks) != 0 {
		t.Fatal("unexpected chunk tags", chunks, err)
	}
	for _, obj := range []storage.Object{root, graphObject(storage.ArtifactChunk, 0), graphObject(storage.ArtifactChunk, 127)} {
		raw, err := s.FetchHead(ctx, obj.Kind, "", obj.Rev)
		if err != nil || !bytes.Equal(raw, obj.Head) {
			t.Fatal(obj.Kind, err)
		}
	}
}

func retireDistributionTag(t *testing.T, s *httptest.Server, o storage.Object) {
	t.Helper()
	name, err := storage.Name(o.Kind, "", o.Rev)
	if err != nil {
		t.Fatal(err)
	}
	req, err := http.NewRequestWithContext(t.Context(), http.MethodDelete, s.URL+"/v2/test/graph/manifests/"+name, nil)
	if err != nil {
		t.Fatal(err)
	}
	client := s.Client()
	client.Timeout = 10 * time.Second
	res, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusAccepted {
		t.Fatal(res.Status)
	}
}
