package oci

import (
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/enbu-net/enbu/pkg/storage"
	"github.com/google/go-containerregistry/pkg/registry"
)

// requestLog records the method and path kind of every registry request.
type requestLog struct {
	mu   sync.Mutex
	seen []string
}

func (l *requestLog) wrap(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		kind := "other"
		for _, part := range []string{"/manifests/", "/blobs/uploads/", "/blobs/", "/tags/list"} {
			if strings.Contains(r.URL.Path, part) {
				kind = part
				break
			}
		}
		l.mu.Lock()
		l.seen = append(l.seen, r.Method+" "+kind)
		l.mu.Unlock()
		next.ServeHTTP(w, r)
	})
}

func (l *requestLog) take() []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	seen := l.seen
	l.seen = nil
	return seen
}

func count(seen []string, want string) int {
	n := 0
	for _, s := range seen {
		if s == want {
			n++
		}
	}
	return n
}

// A root costs one tagged manifest read and its layer, a dependency then
// only its layer; locating without reading the root costs the manifest
// alone; publishing a protocol object never asks whether it exists first.
func TestArtifactGraphRoundTrips(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	requests := &requestLog{}
	server := httptest.NewServer(requests.wrap(registry.New(registry.Logger(log.New(io.Discard, "", 0)))))
	defer server.Close()
	s, err := newOCI(server.Listener.Addr().String()+"/team/repo", nil, true, nil)
	if err != nil {
		t.Fatal(err)
	}
	dep := storage.Object{Kind: storage.ArtifactKeys, Head: []byte("keys")}
	dep.Rev = storage.Sum(dep.Head)
	root := storage.Object{Kind: storage.ArtifactControl, Head: []byte("control")}
	root.Rev = storage.Sum(root.Head)
	publisher := s.graph()
	for _, o := range []storage.Object{dep, root} {
		if err := publisher.Publish(ctx, o); err != nil {
			t.Fatal(err)
		}
	}
	published := requests.take()
	if n := count(published, "HEAD /blobs/"); n != 1 {
		t.Fatalf("publishing asked for %d blobs first, want only the shared config: %v", n, published)
	}

	reader := s.graph()
	if _, err := reader.FetchHead(ctx, storage.ArtifactControl, root.Rev); err != nil {
		t.Fatal(err)
	}
	if _, err := reader.FetchHead(ctx, storage.ArtifactKeys, dep.Rev); err != nil {
		t.Fatal(err)
	}
	if seen := requests.take(); len(seen) != 3 || count(seen, "GET /manifests/") != 1 || count(seen, "GET /blobs/") != 2 {
		t.Fatalf("root and dependency read with %v, want one manifest and two layers", seen)
	}

	locator := s.graph()
	if err := locator.IndexArtifactRoot(ctx, storage.ArtifactControl, root.Rev); err != nil {
		t.Fatal(err)
	}
	if seen := requests.take(); len(seen) != 1 || seen[0] != "GET /manifests/" {
		t.Fatalf("locating read %v, want the manifest alone", seen)
	}
	raw, err := locator.FetchHead(ctx, storage.ArtifactKeys, dep.Rev)
	if err != nil || string(raw) != "keys" {
		t.Fatalf("dependency after locating: %q %v", raw, err)
	}
	if err := locator.IndexArtifactRoot(ctx, storage.ArtifactKeys, dep.Rev); err == nil {
		t.Fatal("a dependency is not a root")
	}
}
