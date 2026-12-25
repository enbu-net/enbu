//go:build enbu_next_candidate

package nextcandidate_test

import (
	"encoding/json"
	"io"
	"net/http"
	"strconv"
	"strings"

	"github.com/opencontainers/go-digest"
	ocispec "github.com/opencontainers/image-spec/specs-go/v1"
)

func fixtureRepoPrefix(path string) (string, bool) {
	for _, name := range []string{controlRepo, dataRepo} {
		prefix := "/v2/" + name
		if strings.HasPrefix(path, prefix+"/") {
			return prefix, true
		}
	}
	return "", false
}

// Called under the registry mutex by ServeHTTP.
func (r *taggedRegistry) writeHTTP(w http.ResponseWriter, req *http.Request) {
	prefix, ok := fixtureRepoPrefix(req.URL.Path)
	if !ok {

		http.NotFound(w, req)
		return
	}
	rel := strings.TrimPrefix(req.URL.Path, prefix)
	switch req.Method {
	case http.MethodHead:
		if strings.HasPrefix(rel, "/blobs/") {

			r.head(w, req.URL.Path)
			return
		}
	case http.MethodPost:
		if rel == "/blobs/uploads/" {

			r.beginUpload(w, prefix)
			return
		}
	case http.MethodPut:
		if strings.HasPrefix(rel, "/blobs/uploads/") {

			r.finishUpload(w, req, prefix)
			return
		}
		if ref, ok := strings.CutPrefix(rel, "/manifests/"); ok {
			r.putManifest(w, req, prefix, ref)
			return
		}
	}

	http.Error(w, "unsupported synthetic fixture method/path", http.StatusMethodNotAllowed)
}
func (r *taggedRegistry) head(w http.ResponseWriter, path string) {
	v, ok := r.objects[path]
	if !ok {
		http.NotFound(w, &http.Request{})
		return
	}
	w.Header().Set("Content-Type", v.media)
	w.Header().Set("Content-Length", strconv.Itoa(len(v.raw)))
	w.Header().Set("Docker-Content-Digest", v.digest.String())
	w.WriteHeader(http.StatusOK)
}
func (r *taggedRegistry) beginUpload(w http.ResponseWriter, prefix string) {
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
func (r *taggedRegistry) finishUpload(w http.ResponseWriter, req *http.Request, prefix string) {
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

	if r.dropNextBlob {
		r.dropNextBlob = false
	} else {
		r.objects[path] = localObject{raw: raw, media: "application/octet-stream", digest: d}
	}
	w.Header().Set("Location", path)
	w.Header().Set("Docker-Content-Digest", d.String())
	w.WriteHeader(http.StatusCreated)
}
func (r *taggedRegistry) putManifest(w http.ResponseWriter, req *http.Request, prefix, reference string) {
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
		v, ok := r.objects[prefix+"/blobs/"+desc.Digest.String()]
		if !ok || int64(len(v.raw)) != desc.Size || digest.FromBytes(v.raw) != desc.Digest {
			http.Error(w, "absent or corrupt exact repository blob", http.StatusBadRequest)
			return
		}
	}
	path := prefix + "/manifests/" + d.String()
	r.objects[path] = localObject{raw: raw, media: ocispec.MediaTypeImageManifest, digest: d}
	r.accepted++
	w.Header().Set("Location", path)
	w.Header().Set("Docker-Content-Digest", d.String())
	w.WriteHeader(http.StatusCreated)
}
