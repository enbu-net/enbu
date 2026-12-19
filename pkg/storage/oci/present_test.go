package oci

import (
	"bytes"
	"io"
	"net/http"
	"strconv"
	"strings"
	"testing"

	"github.com/enbu-net/enbu/pkg/storage"
	"github.com/opencontainers/go-digest"
	ocispec "github.com/opencontainers/image-spec/specs-go/v1"
)

// tagOnly serves a manifest for one tag and 404 for everything else, the
// shape of a root whose layers are gone.
type tagOnly struct{ tag string }

func (t tagOnly) RoundTrip(r *http.Request) (*http.Response, error) {
	resp := &http.Response{Request: r, Header: make(http.Header), StatusCode: http.StatusNotFound, Body: http.NoBody}
	if strings.HasSuffix(r.URL.Path, "/manifests/"+t.tag) {
		body := []byte(`{"schemaVersion":2,"mediaType":"` + ocispec.MediaTypeImageManifest + `"}`)
		resp.StatusCode = http.StatusOK
		resp.Header.Set("Content-Type", ocispec.MediaTypeImageManifest)
		resp.Header.Set("Docker-Content-Digest", digest.FromBytes(body).String())
		resp.Header.Set("Content-Length", strconv.Itoa(len(body)))
		resp.ContentLength = int64(len(body))
		resp.Body = io.NopCloser(bytes.NewReader(body))
	}
	return resp, nil
}

// A root whose tag resolves is present even when reading it fails on a
// missing layer: prune must not take it for deleted.
func TestPresentAnswersRootsFromTheirTag(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	kept, gone := storage.SumString("kept"), storage.SumString("gone")
	name, err := storage.Name(storage.ArtifactCommit, kept)
	if err != nil {
		t.Fatal(err)
	}
	s, err := newOCI("registry.example/team/repo", nil, true, tagOnly{tag: name})
	if err != nil {
		t.Fatal(err)
	}
	store := storage.MapErrors(s.graph(), func(err error) error { return err })
	if _, err := store.FetchHead(ctx, storage.ArtifactCommit, kept); err == nil {
		t.Fatal("read a root without its layers")
	}
	if ok, err := storage.Present(ctx, store, storage.ArtifactCommit, kept); err != nil || !ok {
		t.Fatalf("tagged root: present=%v, %v", ok, err)
	}
	if ok, err := storage.Present(ctx, store, storage.ArtifactCommit, gone); err != nil || ok {
		t.Fatalf("untagged root: present=%v, %v", ok, err)
	}
}
