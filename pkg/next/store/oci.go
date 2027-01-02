package store

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/enbu-net/enbu/pkg/next"
	"github.com/enbu-net/enbu/pkg/storage"
	"github.com/enbu-net/enbu/pkg/storage/oci"
	"github.com/opencontainers/go-digest"
	ocispec "github.com/opencontainers/image-spec/specs-go/v1"
	"oras.land/oras-go/v2/errdef"
	"oras.land/oras-go/v2/registry/remote"
	"oras.land/oras-go/v2/registry/remote/auth"
)

// OCI isolates the listed inbox from permanent controls and live chunks.
// The Distribution API cannot enforce create-only tags. A registry policy
// enforcing immutable control tags is required for concurrent administrators.
type OCI struct {
	inbox, control             *remote.Repository
	deleteInbox, deleteControl *oci.GHCRPackages
}

func NewOCI(ref string, credential auth.CredentialFunc, transport http.RoundTripper, deleteToken func() (string, error)) (*OCI, error) {
	cli := &http.Client{Timeout: 90 * time.Second, Transport: transport}
	registry := &auth.Client{Client: cli, Credential: credential, Cache: auth.NewCache()}
	r := &OCI{}
	for name, dst := range map[string]**remote.Repository{ref: &r.inbox, ref + "-control": &r.control} {
		repo, err := remote.NewRepository(name)
		if err != nil || repo.Reference.Reference != "" {
			return nil, next.ErrInvalid
		}
		repo.Client = registry
		repo.TagListPageSize = tagPage
		*dst = repo
	}
	if deleteToken != nil {
		r.deleteInbox, _ = oci.GHCRPackagesFor(ref, deleteToken)
		r.deleteControl, _ = oci.GHCRPackagesFor(ref+"-control", deleteToken)
		if r.deleteInbox != nil && r.deleteControl != nil {
			r.deleteInbox.Client, r.deleteControl.Client = cli, cli
		}
	}
	return r, nil
}

func (r *OCI) repo(k string) *remote.Repository {
	if strings.HasPrefix(k, "e-") {
		return r.inbox
	}
	return r.control
}

// tagPage asks for large pages. The registry may answer with smaller ones.
const tagPage = 1000

const objectType = "application/vnd.enbu.next.v1+cbor"
const keyAnnotation = "io.enbu.next.name"

func (r *OCI) Get(ctx context.Context, k string) ([]byte, error) {
	if !validKey(k) {
		return nil, next.ErrInvalid
	}
	repo := r.repo(k)
	desc, reader, err := repo.FetchReference(ctx, k)
	if errors.Is(err, errdef.ErrNotFound) {
		return nil, next.ErrAbsent
	}
	if err != nil {
		return nil, err
	}
	defer func() { _ = reader.Close() }()
	manifest, err := bounded(reader, 64<<10)
	if err != nil {
		return nil, err
	}
	var m ocispec.Manifest
	if desc.Digest != digest.FromBytes(manifest) || json.Unmarshal(manifest, &m) != nil || len(m.Layers) != 1 ||
		m.Annotations[keyAnnotation] != k || m.SchemaVersion != 2 || m.MediaType != ocispec.MediaTypeImageManifest {
		return nil, next.ErrInvalid
	}
	layer := m.Layers[0]
	if layer.MediaType != objectType || layer.Size <= 0 || layer.Size > next.MaxObject ||
		layer.Digest.Validate() != nil || layer.Digest.Algorithm() != digest.SHA256 || len(layer.URLs) != 0 || layer.Data != nil {
		return nil, next.ErrInvalid
	}
	body, err := repo.Blobs().Fetch(ctx, layer)
	if err != nil {
		return nil, err
	}
	defer func() { _ = body.Close() }()
	raw, err := bounded(body, layer.Size)
	if err != nil {
		return nil, err
	}
	if int64(len(raw)) != layer.Size || digest.FromBytes(raw) != layer.Digest {
		return nil, next.ErrInvalid
	}
	return raw, nil
}

func descriptor(kind string, b []byte) ocispec.Descriptor {
	return ocispec.Descriptor{MediaType: kind, Digest: digest.FromBytes(b), Size: int64(len(b))}
}

func (r *OCI) Create(ctx context.Context, k string, b []byte) error {
	if !validKey(k) || len(b) > next.MaxObject {
		return next.ErrInvalid
	}
	// Establish the listed repository before publishing genesis. Later
	// a missing repository must not be mistaken for an empty inbox.
	if k == "r-00000000000000000000" {
		if err := r.Create(ctx, "e-format", []byte("enbu.next.inbox.5")); err != nil {
			return err
		}
	}
	existing, err := r.Get(ctx, k)
	if err == nil {
		if !bytes.Equal(existing, b) {
			return next.ErrFork
		}
		return nil
	}
	if !errors.Is(err, next.ErrAbsent) {
		return err
	}
	repo := r.repo(k)
	empty := []byte("{}")
	m := ocispec.Manifest{MediaType: ocispec.MediaTypeImageManifest, Config: descriptor(ocispec.MediaTypeEmptyJSON, empty),
		Layers: []ocispec.Descriptor{descriptor(objectType, b)}, Annotations: map[string]string{keyAnnotation: k},
		SchemaVersion: 2}
	for _, p := range []struct {
		d *ocispec.Descriptor
		b []byte
	}{{&m.Config, empty}, {&m.Layers[0], b}} {
		if err := repo.Blobs().Push(ctx, *p.d, bytes.NewReader(p.b)); err != nil && !errors.Is(err, errdef.ErrAlreadyExists) {
			return err
		}
	}
	raw, err := json.Marshal(m)
	if err != nil {
		return err
	}
	return repo.PushReference(ctx, descriptor(m.MediaType, raw), bytes.NewReader(raw), k)
}

func (r *OCI) List(ctx context.Context, prefix string) ([]string, error) {
	// Only the inbox and stream-part prefixes may be enumerated. A
	// duplicate cancellation checks its own exact stream for remaining parts.
	if !validKey(prefix) || (!strings.HasPrefix(prefix, "e-") && !strings.HasPrefix(prefix, "b-")) {
		return nil, next.ErrInvalid
	}
	// Read every page. The distribution spec orders tags lexically, but a
	// registry that lists them otherwise would make "last" or an early stop
	// drop keys without any sign, and a missing change is worse than a request.
	var keys []string

	err := r.repo(prefix).Tags(ctx, "", func(tags []string) error {

		for _, tag := range tags {
			if strings.HasPrefix(tag, prefix) && validKey(tag) {
				if len(keys) >= listLimit {
					return next.ErrLimit
				}
				keys = append(keys, tag)
			}
		}
		return nil
	})

	return keys, err
}

func (r *OCI) Delete(ctx context.Context, k string) error {
	d := r.deleteControl
	if r.repo(k) == r.inbox {
		d = r.deleteInbox
	}
	if d == nil || !validKey(k) || strings.HasPrefix(k, controlPrefix) {
		return next.ErrDenied
	}
	err := d.DeleteTag(ctx, k)
	if errors.Is(err, storage.ErrNotFound) {
		if _, check := r.Get(ctx, k); errors.Is(check, next.ErrAbsent) {
			return next.ErrAbsent
		}
	}
	return err
}
