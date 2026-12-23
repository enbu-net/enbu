package oci

import (
	"bytes"
	"errors"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"

	"github.com/enbu-net/enbu/pkg/storage"
	"github.com/opencontainers/go-digest"
	ocispec "github.com/opencontainers/image-spec/specs-go/v1"
)

func taggedBodyFixture(tb testing.TB, body []byte, declared digest.Digest) *artifactGraph {
	tb.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", ocispec.MediaTypeImageManifest)
		w.Header().Set("Content-Length", strconv.Itoa(len(body)))
		w.Header().Set("Docker-Content-Digest", declared.String())
		_, _ = w.Write(body)
	}))
	tb.Cleanup(server.Close)
	s, err := newOCI(server.Listener.Addr().String()+"/team/repo", nil, true, nil)
	if err != nil {
		tb.Fatal(err)
	}
	return s.graph()
}

func TestTaggedManifestBodyChecksDigestAndSize(t *testing.T) {
	t.Parallel()
	body := bytes.Repeat([]byte("manifest"), 8000)
	dig := digest.FromBytes(body)
	g := taggedBodyFixture(t, body, dig)
	desc, got, err := g.fetchTag(t.Context(), "tag")
	if err != nil || desc.Digest != dig || !bytes.Equal(got, body) {
		t.Fatalf("tagged manifest: size %d, error %v", len(got), err)
	}
	g = taggedBodyFixture(t, body, digest.FromBytes([]byte("other")))
	if _, _, err := g.fetchTag(t.Context(), "tag"); !errors.Is(err, storage.ErrCorrupt) {
		t.Fatalf("wrong digest: %v", err)
	}
	large := bytes.Repeat([]byte{1}, storage.MaxHeadBytes+1)
	g = taggedBodyFixture(t, large, digest.FromBytes(large))
	if _, _, err := g.fetchTag(t.Context(), "tag"); !errors.Is(err, storage.ErrTooLarge) {
		t.Fatalf("oversize: %v", err)
	}
}

func BenchmarkTaggedManifestBody(b *testing.B) {
	body := bytes.Repeat([]byte("manifest"), 8000)
	g := taggedBodyFixture(b, body, digest.FromBytes(body))
	b.ReportAllocs()
	for b.Loop() {
		if _, got, err := g.fetchTag(b.Context(), "tag"); err != nil || !bytes.Equal(got, body) {
			b.Fatal(err)
		}
	}
}
