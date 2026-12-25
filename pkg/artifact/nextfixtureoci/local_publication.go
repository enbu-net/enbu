package nextfixtureoci

import (
	"bytes"
	"context"
	"errors"
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/nexttrust"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
	"github.com/opencontainers/go-digest"
	"oras.land/oras-go/v2/registry/remote"
)

type LocalFixturePublicationMode uint8

const (
	CheckEveryReferencedBlob LocalFixturePublicationMode = iota + 1
	ReuseUploadedBlobInOperation
)

type LocalFixturePublicationBudget struct {
	Roots             nexttrust.CandidateOCIBudget
	MaxBlobBytes      int
	MaxPublishedBytes uint64
	Mode              LocalFixturePublicationMode
}
type LocalFixturePublicationReceipt struct {
	Bindings                                                          []nexttrust.CandidateOCIRootBinding
	ExistenceChecks, UploadedBlobs, ManifestPuts, ReusedUploadedBlobs int
	UploadedBytes, ManifestBytes                                      uint64
	PerRoot                                                           []LocalFixtureRootReceipt
}
type LocalFixtureRootReceipt struct {
	ExistenceChecks, UploadedBlobs, ManifestPuts, ReusedUploadedBlobs int
	UploadedBytes, ManifestBytes                                      uint64
}

type LocalFixturePublisher struct {
	repos map[nexttrust.CandidateFixturePlacement]*remote.Repository
}

var ErrLocalPublishOnly = errors.New("candidate publication is restricted to explicit local OCI HEAD/POST/PUT")

type localPublishTransport struct {
	base         *http.Transport
	host, prefix string
}

func (c *localPublishTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if req.URL.Scheme != "http" || req.URL.Host != c.host || req.URL.User != nil || !strings.HasPrefix(req.URL.Path, c.prefix) {
		return nil, ErrLocalPublishOnly
	}
	rel := strings.TrimPrefix(req.URL.Path, c.prefix)
	if !candidatePublishRequest(req, rel) {
		return nil, ErrLocalPublishOnly
	}
	return c.base.RoundTrip(req)
}
func validSHA256(s string) bool {
	d := digest.Digest(s)
	return d.Validate() == nil && d.Algorithm() == digest.SHA256
}

const localUploadPath = "blobs/uploads/"

func candidatePublishRequest(req *http.Request, rel string) bool {
	switch req.Method {
	case http.MethodHead:
		return strings.HasPrefix(rel, "blobs/") && validSHA256(strings.TrimPrefix(rel, "blobs/")) && req.URL.RawQuery == ""
	case http.MethodPost:
		return rel == localUploadPath && req.URL.RawQuery == ""
	case http.MethodPut:
		if ref, ok := strings.CutPrefix(rel, "manifests/"); ok {
			return validSHA256(ref) && req.URL.RawQuery == ""
		}
		if id, ok := strings.CutPrefix(rel, localUploadPath); ok {
			q := req.URL.Query()
			return id != "" && !strings.Contains(id, "/") && len(q) == 1 && len(q["digest"]) == 1 && validSHA256(q.Get("digest"))
		}
	}
	return false
}
func publisherRepo(host, name string) (*remote.Repository, error) {
	dialer := &net.Dialer{}
	base := &http.Transport{DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
		if addr != host {
			return nil, ErrLocalPublishOnly
		}
		return dialer.DialContext(ctx, network, host)
	}}
	c := &http.Client{Transport: &localPublishTransport{base: base, host: host, prefix: "/v2/" + name + "/"}, Timeout: 30 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	return localRepo(host, name, c)
}

// NewLocalFixturePublisher is an explicitly loopback-only synthetic
// publication shell, independent from the read-only adapter. The client
// cannot send GET/list, delete, tags, external redirects, credentials,
// arbitrary repository endpoints or writes outside the local registry.
func NewLocalFixturePublisher(host, control, data string) (*LocalFixturePublisher, error) {
	if !loopbackHost(host) || control == data {
		return nil, artifact.ErrInvalid
	}
	c, err := publisherRepo(host, control)
	if err != nil {
		return nil, err
	}
	d, err := publisherRepo(host, data)
	if err != nil {
		return nil, err
	}
	return &LocalFixturePublisher{repos: map[nexttrust.CandidateFixturePlacement]*remote.Repository{nexttrust.CandidateFixtureControl: c, nexttrust.CandidateFixtureData: d}}, nil
}

type publicationBlobKey struct {
	placement nexttrust.CandidateFixturePlacement
	digest    digest.Digest
}
type localPublication struct {
	publisher *LocalFixturePublisher
	budget    LocalFixturePublicationBudget
	uploaded  map[publicationBlobKey]int64
	receipt   LocalFixturePublicationReceipt
}

// Publish performs actual OCI blob POST+PUT and immutable manifest PUT
// against a local registry. The optional operation cache contains only
// blobs this same operation successfully uploaded to that exact repo.
// Unknown existing blobs are not counted as verified cache entries.
func (p *LocalFixturePublisher) Publish(ctx context.Context, bundles []nexttrust.CandidateFixtureBundle, locs []nexttrust.CandidateFixtureLocator, b *LocalFixturePublicationBudget) (*LocalFixturePublicationReceipt, error) {
	if p == nil || b == nil || len(bundles) != len(locs) || len(bundles) > b.Roots.MaxRoots || b.MaxBlobBytes <= 0 || b.Mode != CheckEveryReferencedBlob && b.Mode != ReuseUploadedBlobInOperation {
		return nil, artifact.ErrInvalid
	}
	op := &localPublication{publisher: p, budget: *b, uploaded: make(map[publicationBlobKey]int64), receipt: LocalFixturePublicationReceipt{Bindings: make([]nexttrust.CandidateOCIRootBinding, 0, len(bundles))}}
	for i := range bundles {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		root, err := nexttrust.EncodeCandidateOCIFixtureRoot(&bundles[i], &locs[i], b.Roots)
		if err != nil {
			return nil, err
		}
		if err = op.publishRoot(ctx, root); err != nil {
			return nil, err
		}
	}
	return &op.receipt, nil
}
func (p *localPublication) consume(bytes uint64) error {
	if bytes > p.budget.MaxPublishedBytes {
		return nextwire.ErrPayloadBudget
	}
	p.budget.MaxPublishedBytes -= bytes
	return nil
}
func (p *localPublication) publishRoot(ctx context.Context, root *nexttrust.CandidateOCIFixtureEncodedRoot) error {
	before := LocalFixtureRootReceipt{ExistenceChecks: p.receipt.ExistenceChecks, UploadedBlobs: p.receipt.UploadedBlobs, ManifestPuts: p.receipt.ManifestPuts, ReusedUploadedBlobs: p.receipt.ReusedUploadedBlobs, UploadedBytes: p.receipt.UploadedBytes, ManifestBytes: p.receipt.ManifestBytes}
	placement := root.Binding.Locator.Placement
	repo := p.publisher.repos[placement]
	if repo == nil {
		return artifact.ErrInvalid
	}
	for i := range root.Blobs {
		if err := p.publishBlob(ctx, repo, placement, &root.Blobs[i]); err != nil {
			return err
		}
	}
	if err := p.consume(uint64(len(root.ManifestBytes))); err != nil {
		return err
	}
	if err := repo.Manifests().Push(ctx, root.Manifest, bytes.NewReader(root.ManifestBytes)); err != nil {
		return err
	}
	p.receipt.ManifestPuts++
	p.receipt.ManifestBytes += uint64(len(root.ManifestBytes))
	p.receipt.Bindings = append(p.receipt.Bindings, root.Binding)
	p.receipt.PerRoot = append(p.receipt.PerRoot, LocalFixtureRootReceipt{ExistenceChecks: p.receipt.ExistenceChecks - before.ExistenceChecks, UploadedBlobs: p.receipt.UploadedBlobs - before.UploadedBlobs, ManifestPuts: p.receipt.ManifestPuts - before.ManifestPuts, ReusedUploadedBlobs: p.receipt.ReusedUploadedBlobs - before.ReusedUploadedBlobs, UploadedBytes: p.receipt.UploadedBytes - before.UploadedBytes, ManifestBytes: p.receipt.ManifestBytes - before.ManifestBytes})
	return nil
}
func (p *localPublication) publishBlob(ctx context.Context, repo *remote.Repository, placement nexttrust.CandidateFixturePlacement, blob *nexttrust.CandidateOCIFixtureBlob) error {
	d := &blob.Descriptor
	if d.Size <= 0 || d.Size > int64(p.budget.MaxBlobBytes) {
		return nextwire.ErrPayloadBudget
	}
	if int64(len(blob.Bytes)) != d.Size || digest.FromBytes(blob.Bytes) != d.Digest {
		return nexttrust.ErrReference
	}
	key := publicationBlobKey{placement: placement, digest: d.Digest}
	if p.budget.Mode == ReuseUploadedBlobInOperation {
		if size, ok := p.uploaded[key]; ok {
			if size != d.Size {
				return nexttrust.ErrReference
			}
			p.receipt.ReusedUploadedBlobs++
			return nil
		}
	}
	p.receipt.ExistenceChecks++
	exists, err := repo.Blobs().Exists(ctx, *d)
	if err != nil {
		return err
	}
	if exists {
		return nil
	}
	if err = p.consume(uint64(d.Size)); err != nil {
		return err
	}
	if err = repo.Blobs().Push(ctx, *d, bytes.NewReader(blob.Bytes)); err != nil {
		return err
	}
	p.receipt.UploadedBlobs++
	p.receipt.UploadedBytes += uint64(d.Size)
	p.uploaded[key] = d.Size
	return nil
}
