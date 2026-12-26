// Package nextfixtureoci is the isolated loopback-only imperative shell
// for nexttrust's candidate fixture OCI reader. It never publishes,
// lists, discovers tags or uses ambient credentials.
package nextfixtureoci

import (
	"context"
	"encoding/hex"
	"errors"
	"io"
	"net"
	"net/http"
	"strconv"
	"time"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/nexttrust"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
	"github.com/opencontainers/go-digest"
	ocispec "github.com/opencontainers/image-spec/specs-go/v1"
	"oras.land/oras-go/v2/registry/remote"
)

type localTransport struct {
	repos map[nexttrust.CandidateFixturePlacement]*remote.Repository
	base  *http.Transport
}

// CloseIdleConnections releases the loopback HTTP pool without touching
// an in-flight operation or any independently verified object state.
func (t *localTransport) CloseIdleConnections() { t.base.CloseIdleConnections() }

var ErrReadOnly = errors.New("candidate OCI fixture accepts loopback GET/HEAD only")

type localReadOnlyTransport struct {
	base *http.Transport
	host string
}

func (c *localReadOnlyTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if req.Method != http.MethodGet && req.Method != http.MethodHead || req.URL.Scheme != "http" || req.URL.Host != c.host || req.URL.User != nil {
		return nil, ErrReadOnly
	}
	return c.base.RoundTrip(req)
}

func loopbackHost(host string) bool {
	ip, port, err := net.SplitHostPort(host)
	if err != nil || !net.ParseIP(ip).IsLoopback() {
		return false
	}
	p, err := strconv.Atoi(port)
	return err == nil && p > 0 && p <= 65535
}
func localRepo(host, name string, client *http.Client) (*remote.Repository, error) {
	r, err := remote.NewRepository(host + "/" + name)
	if err != nil {
		return nil, err
	}
	if r.Reference.Registry != host || r.Reference.Reference != "" || r.Reference.Repository != name {
		return nil, artifact.ErrInvalid
	}
	r.PlainHTTP = true
	r.Client = client
	return r, nil
}

// NewLocalReader provides only explicit loopback registry reads. It
// disables proxies, redirects, ambient Docker credentials and write
// methods. nexttrust independently checks all untrusted returned bytes.
func NewLocalReader(host, control, data string, bindings []nexttrust.CandidateOCIRootBinding, budget nexttrust.CandidateOCIBudget) (*nexttrust.CandidateFixtureOCIReader, error) {
	source, err := NewLocalReadTransport(host, control, data)
	if err != nil {
		return nil, err
	}
	return nexttrust.NewCandidateFixtureOCIReader(source, bindings, budget)
}

// NewLocalReadTransport creates only the existing loopback GET/HEAD
// boundary, without a route map, for checked local checkpoint reopen.
func NewLocalReadTransport(host, control, data string) (nexttrust.CandidateOCITransport, error) {
	if !loopbackHost(host) || control == data {
		return nil, artifact.ErrInvalid
	}
	dialer := &net.Dialer{}
	// Even if the HTTP library tries another destination, the shell can
	// dial only the prevalidated literal loopback address, never DNS.
	transport := &http.Transport{DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
		if addr != host {
			return nil, ErrReadOnly
		}
		return dialer.DialContext(ctx, network, host)
	}}
	client := &http.Client{Transport: &localReadOnlyTransport{base: transport, host: host}, Timeout: 30 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	c, err := localRepo(host, control, client)
	if err != nil {
		return nil, err
	}
	d, err := localRepo(host, data, client)
	if err != nil {
		return nil, err
	}
	source := &localTransport{base: transport, repos: map[nexttrust.CandidateFixturePlacement]*remote.Repository{nexttrust.CandidateFixtureControl: c, nexttrust.CandidateFixtureData: d}}
	return source, nil
}

// CandidateConcurrentReadSafe marks the actual loopback HTTP transport
// and immutable repository routing map as safe for simultaneous reads.
func (s *localTransport) CandidateConcurrentReadSafe() {}

func (s *localTransport) ReadManifest(ctx context.Context, placement nexttrust.CandidateFixturePlacement, id nexttrust.CandidateOCIManifestID, maxBytes int) (ocispec.Descriptor, []byte, error) {
	repo := s.repos[placement]
	if repo == nil {
		return ocispec.Descriptor{}, nil, artifact.ErrInvalid
	}
	expected := digest.NewDigestFromEncoded(digest.SHA256, hex.EncodeToString(id[:]))
	d, body, err := repo.FetchReference(ctx, expected.String())
	if err != nil {
		return ocispec.Descriptor{}, nil, err
	}
	defer func() { _ = body.Close() }()
	raw, err := readBounded(body, d.Size, maxBytes)
	return d, raw, err
}
func (s *localTransport) ReadBlob(ctx context.Context, placement nexttrust.CandidateFixturePlacement, d *ocispec.Descriptor, maxBytes int) ([]byte, error) {
	repo := s.repos[placement]
	if repo == nil || d == nil {
		return nil, artifact.ErrInvalid
	}
	if d.Size <= 0 || d.Size > int64(maxBytes) {
		return nil, nextwire.ErrPayloadBudget
	}
	body, err := repo.Fetch(ctx, *d)
	if err != nil {
		return nil, err
	}
	defer func() { _ = body.Close() }()
	return readBounded(body, d.Size, maxBytes)
}
func readBounded(body io.Reader, size int64, maxBytes int) ([]byte, error) {
	if size <= 0 || size > int64(maxBytes) || size >= 1<<63-1 {
		return nil, nextwire.ErrPayloadBudget
	}
	return io.ReadAll(io.LimitReader(body, size+1))
}
