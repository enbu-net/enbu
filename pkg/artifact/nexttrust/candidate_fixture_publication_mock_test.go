package nexttrust_test

import (
	"encoding/json"
	"io"
	"net/http"
	"strconv"
	"strings"

	"github.com/opencontainers/go-digest"
	ocispec "github.com/opencontainers/image-spec/specs-go/v1"
)

type fixturePublishingRegistry struct {
	fixtureOCIRegistry
	pending                                        map[string]string
	blobUploads                                    map[string]int
	serial                                         int
	heads, posts, blobPuts, manifestPuts, accepted int
	dropNextBlob                                   bool
	errorAfterManifestAccepted                     bool
}

func newPublishingRegistry() *fixturePublishingRegistry {
	return &fixturePublishingRegistry{responses: make(map[string]fixtureOCIResponse), pending: make(map[string]string), blobUploads: make(map[string]int)}
}
func fixtureRepoPrefix(path string) (string, bool) {
	for _, name := range []string{testControlRepo, testDataRepo} {
		prefix := "/v2/" + name
		if strings.HasPrefix(path, prefix+"/") {
			return prefix, true
		}
	}
	return "", false
}
func (r *fixturePublishingRegistry) ServeHTTP(w http.ResponseWriter, req *http.Request) {
	if req.Method == http.MethodGet {
		r.fixtureOCIRegistry.ServeHTTP(w, req)
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	prefix, ok := fixtureRepoPrefix(req.URL.Path)
	if !ok {
		r.other++
		http.NotFound(w, req)
		return
	}
	rel := strings.TrimPrefix(req.URL.Path, prefix)
	switch req.Method {
	case http.MethodHead:
		if strings.HasPrefix(rel, "/blobs/") {
			r.heads++
			r.head(w, req.URL.Path)
			return
		}
	case http.MethodPost:
		if rel == "/blobs/uploads/" {
			r.posts++
			r.beginUpload(w, prefix)
			return
		}
	case http.MethodPut:
		if strings.HasPrefix(rel, "/blobs/uploads/") {
			r.blobPuts++
			r.finishUpload(w, req, prefix)
			return
		}
		if strings.HasPrefix(rel, "/manifests/") {
			r.manifestPuts++
			r.putManifest(w, req, prefix, strings.TrimPrefix(rel, "/manifests/"))
			return
		}
	}
	r.other++
	http.Error(w, "unsupported synthetic fixture method/path", http.StatusMethodNotAllowed)
}
func (r *fixturePublishingRegistry) head(w http.ResponseWriter, path string) {
	v, ok := r.responses[path]
	if !ok {
		http.NotFound(w, &http.Request{})
		return
	}
	w.Header().Set("Content-Type", v.media)
	w.Header().Set("Content-Length", strconv.Itoa(len(v.body)))
	w.Header().Set("Docker-Content-Digest", v.digest.String())
	w.WriteHeader(http.StatusOK)
}
func (r *fixturePublishingRegistry) beginUpload(w http.ResponseWriter, prefix string) {
	r.serial++
	id := strconv.Itoa(r.serial)
	path := prefix + "/blobs/uploads/" + id
	r.pending[path] = prefix
	w.Header().Set("Location", path)
	w.Header().Set("Docker-Upload-UUID", id)
	w.WriteHeader(http.StatusAccepted)
}
func fixtureUploadBody(req *http.Request) ([]byte, bool) {
	raw, err := io.ReadAll(io.LimitReader(req.Body, 16<<20+1))
	return raw, err == nil && len(raw) <= 16<<20 && (req.ContentLength < 0 || int64(len(raw)) == req.ContentLength)
}
func (r *fixturePublishingRegistry) finishUpload(w http.ResponseWriter, req *http.Request, prefix string) {
	storedPrefix, ok := r.pending[req.URL.Path]
	if !ok || storedPrefix != prefix {
		http.Error(w, "unknown upload", http.StatusNotFound)
		return
	}
	raw, ok := fixtureUploadBody(req)
	d := digest.Digest(req.URL.Query().Get("digest"))
	if !ok || d.Validate() != nil || d.Algorithm() != digest.SHA256 || digest.FromBytes(raw) != d {
		http.Error(w, "wrong blob digest/length", http.StatusBadRequest)
		return
	}
	delete(r.pending, req.URL.Path)
	path := prefix + "/blobs/" + d.String()
	r.blobUploads[path]++
	if r.dropNextBlob {
		r.dropNextBlob = false
	} else {
		r.responses[path] = fixtureOCIResponse{body: raw, media: "application/octet-stream", digest: d}
	}
	w.Header().Set("Location", path)
	w.Header().Set("Docker-Content-Digest", d.String())
	w.WriteHeader(http.StatusCreated)
}
func (r *fixturePublishingRegistry) putManifest(w http.ResponseWriter, req *http.Request, prefix, reference string) {
	raw, ok := fixtureUploadBody(req)
	d := digest.Digest(reference)
	if !ok || d.Validate() != nil || d.Algorithm() != digest.SHA256 || digest.FromBytes(raw) != d {
		http.Error(w, "wrong manifest digest/length", http.StatusBadRequest)
		return
	}
	var m ocispec.Manifest
	if json.Unmarshal(raw, &m) != nil || m.SchemaVersion != 2 || m.MediaType != ocispec.MediaTypeImageManifest || m.Subject != nil {
		http.Error(w, "invalid candidate manifest", http.StatusBadRequest)
		return
	}
	descriptors := append([]ocispec.Descriptor{m.Config}, m.Layers...)
	for i := range descriptors {
		desc := &descriptors[i]
		v, ok := r.responses[prefix+"/blobs/"+desc.Digest.String()]
		if !ok || int64(len(v.body)) != desc.Size || digest.FromBytes(v.body) != desc.Digest {
			http.Error(w, "absent or corrupt exact repository blob", http.StatusBadRequest)
			return
		}
	}
	path := prefix + "/manifests/" + d.String()
	r.responses[path] = fixtureOCIResponse{body: raw, media: ocispec.MediaTypeImageManifest, digest: d}
	r.accepted++
	if r.errorAfterManifestAccepted {
		// Test-only response failure after actual exact immutable
		// manifest acceptance. Caller must independently read back;
		// this does not simulate a process crash or a lost connection.
		http.Error(w, "synthetic post-accept response failure", http.StatusServiceUnavailable)
		return
	}
	w.Header().Set("Location", path)
	w.Header().Set("Docker-Content-Digest", d.String())
	w.WriteHeader(http.StatusCreated)
}

type fixturePublicationCounts struct{ heads, posts, blobPuts, manifestPuts, accepted int }

func (r *fixturePublishingRegistry) publicationCounts() fixturePublicationCounts {
	r.mu.Lock()
	defer r.mu.Unlock()
	return fixturePublicationCounts{heads: r.heads, posts: r.posts, blobPuts: r.blobPuts, manifestPuts: r.manifestPuts, accepted: r.accepted}
}

func (r *fixturePublishingRegistry) blobUploadCount(path string) int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.blobUploads[path]
}
