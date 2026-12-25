package nexttrust_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/nextfixtureoci"
	"github.com/enbu-net/enbu/pkg/artifact/nexttrust"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
	"github.com/opencontainers/go-digest"
	ocispec "github.com/opencontainers/image-spec/specs-go/v1"
)

const testControlRepo = "fixture-control"
const testDataRepo = "fixture-data"

type fixtureOCIResponse struct {
	body     []byte
	media    string
	digest   digest.Digest
	redirect bool
}
type fixtureOCIRegistry struct {
	mu                      sync.Mutex
	responses               map[string]fixtureOCIResponse
	manifests, blobs, other int
}
type fixtureOCIOptions struct{ duplicateJSON, duplicateDescriptor, badManifest, badBlob, badSize, redirect, wrongRootBinding bool }

func fixtureOCIRepository(loc *nexttrust.CandidateFixtureLocator) string {
	if loc.Placement == nexttrust.CandidateFixtureControl {
		return testControlRepo
	}
	return testDataRepo
}
func (r *fixtureOCIRegistry) ServeHTTP(w http.ResponseWriter, req *http.Request) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if req.Method != http.MethodGet {
		r.other++
		http.Error(w, "fixture read-only", http.StatusMethodNotAllowed)
		return
	}
	switch {
	case strings.Contains(req.URL.Path, "/manifests/"):
		r.manifests++
	case strings.Contains(req.URL.Path, "/blobs/"):
		r.blobs++
	default:
		r.other++
		http.NotFound(w, req)
		return
	}
	response, ok := r.responses[req.URL.Path]
	if !ok {
		http.NotFound(w, req)
		return
	}
	if response.redirect {
		http.Redirect(w, req, "/unexpected", http.StatusFound)
		return
	}
	w.Header().Set("Content-Type", response.media)
	w.Header().Set("Docker-Content-Digest", response.digest.String())
	w.Header().Set("Content-Length", strconv.Itoa(len(response.body)))
	_, _ = w.Write(response.body)
}
func fixtureOCIManifest(loc *nexttrust.CandidateFixtureLocator) ocispec.Manifest {
	m := ocispec.Manifest{SchemaVersion: 2, MediaType: ocispec.MediaTypeImageManifest, Config: ocispec.Descriptor{MediaType: ocispec.MediaTypeEmptyJSON, Digest: digest.FromBytes([]byte("{}")), Size: 2}, Annotations: map[string]string{
		"enbu.fixture.root":            hex.EncodeToString(loc.Root[:]),
		"enbu.fixture.owner.statement": hex.EncodeToString(loc.Owner.Statement[:]),
		"enbu.fixture.owner.object":    hex.EncodeToString(loc.Owner.Object[:]),
		"enbu.fixture.role":            strconv.Itoa(int(loc.Role)),
		"enbu.fixture.placement":       strconv.Itoa(int(loc.Placement)),
		"enbu.fixture.index":           hex.EncodeToString(loc.Manifest[:]),
	}}
	return m
}
func fixtureOCIObject(raw []byte) ocispec.Descriptor {
	return ocispec.Descriptor{MediaType: "application/vnd.enbu.fixture.object.v1", Digest: digest.FromBytes(raw), Size: int64(len(raw))}
}
func fixtureOCIRegistryFor(t *testing.T, f *candidateBuilt, opt fixtureOCIOptions) (*fixtureOCIRegistry, []nexttrust.CandidateOCIRootBinding) {
	t.Helper()
	r := &fixtureOCIRegistry{responses: map[string]fixtureOCIResponse{}}
	bindings := make([]nexttrust.CandidateOCIRootBinding, 0, len(f.bundles))
	for i := range f.bundles {
		bundle := &f.bundles[i]
		loc := &f.locators[i]
		m := fixtureOCIManifest(loc)
		prefix := "/v2/" + fixtureOCIRepository(loc)
		for j, raw := range bundle.Objects {
			d := fixtureOCIObject(raw)
			wire := raw
			if i == 0 && j == 0 && opt.badBlob {
				wire = bytes.Clone(raw)
				wire[0] ^= 1
			}
			r.responses[prefix+"/blobs/"+d.Digest.String()] = fixtureOCIResponse{body: wire, media: d.MediaType, digest: d.Digest}
			if i == 0 && j == 0 && opt.badSize {
				d.Size++
			}
			m.Layers = append(m.Layers, d)
		}
		if i == 0 && opt.wrongRootBinding {
			m.Annotations["enbu.fixture.role"] = "99"
		}
		if i == 0 && opt.duplicateDescriptor {
			m.Layers = append(m.Layers, m.Layers[0])
		}
		raw, err := json.Marshal(m)
		if err != nil {
			t.Fatal(err)
		}
		if i == 0 && opt.duplicateJSON {
			raw = append([]byte(`{"schemaVersion":2,`), raw[1:]...)
		}
		id := nexttrust.CandidateOCIManifestID(sha256.Sum256(raw))
		dgst := digest.FromBytes(raw)
		if i == 0 && opt.badManifest {
			raw = bytes.Clone(raw)
			raw[0] ^= 1
		}
		r.responses[prefix+"/manifests/"+dgst.String()] = fixtureOCIResponse{body: raw, media: ocispec.MediaTypeImageManifest, digest: dgst, redirect: i == 0 && opt.redirect}
		bindings = append(bindings, nexttrust.CandidateOCIRootBinding{Locator: *loc, Manifest: id})
	}
	return r, bindings
}
func newFixtureOCIReader(t *testing.T, f *candidateBuilt, opt fixtureOCIOptions) (*nexttrust.CandidateFixtureOCIReader, *fixtureOCIRegistry) {
	t.Helper()
	r, bindings := fixtureOCIRegistryFor(t, f, opt)
	srv := httptest.NewServer(r)
	t.Cleanup(srv.Close)
	reader, err := nextfixtureoci.NewLocalReader(strings.TrimPrefix(srv.URL, "http://"), testControlRepo, testDataRepo, bindings, nexttrust.CandidateOCIBudget{MaxRoots: max(16, len(bindings)), MaxManifestBytes: 8 << 20, MaxObjectsPerRoot: 4096})
	if err != nil {
		t.Fatal(err)
	}
	return reader, r
}
func (r *fixtureOCIRegistry) counts() (int, int, int) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.manifests, r.blobs, r.other
}
func TestCandidateOCISmallReadOnlyParityAndOperationCache(t *testing.T) {
	t.Parallel()
	f := buildCandidateFixture(t, candidateOptions{cut: true})
	reader, registry := newFixtureOCIReader(t, &f, fixtureOCIOptions{})
	expect, err := nexttrust.RunCandidateFixtureReplay(t.Context(), f.reader, &f.in, candidateBudget)
	if err != nil {
		t.Fatal(err)
	}
	out, err := nexttrust.RunCandidateFixtureReplay(t.Context(), reader, &f.in, candidateBudget)
	if err != nil || out == nil || out.ViewDigest != expect.ViewDigest || out.CheckedSuccessor == nil || *out.CheckedSuccessor != *expect.CheckedSuccessor {
		t.Fatal(out, err)
	}
	m, b, other := registry.counts()
	if m != 11 || b > 24 || b == 0 || other != 0 {
		t.Fatal(m, b, other)
	}
	if _, err := nexttrust.RunCandidateFixtureReplay(t.Context(), reader, &f.in, candidateBudget); err != nil {
		t.Fatal(err)
	}
	m2, b2, other := registry.counts()
	if m2 != 2*m || b2 != 2*b || other != 0 {
		t.Fatal(m, b, m2, b2, other)
	}
	t.Logf("one operation: %d exact manifest GETs, %d exact blob GETs", m, b)
}
func TestCandidateOCIFailsClosedOnManifestAndBlobMismatch(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name string
		opt  fixtureOCIOptions
		want error
	}{
		{"duplicate JSON key", fixtureOCIOptions{duplicateJSON: true}, artifact.ErrInvalid},
		{"duplicate descriptor", fixtureOCIOptions{duplicateDescriptor: true}, artifact.ErrInvalid},
		{"wrong manifest body", fixtureOCIOptions{badManifest: true}, nexttrust.ErrReference},
		{"wrong blob body", fixtureOCIOptions{badBlob: true}, nexttrust.ErrReference},
		{"wrong descriptor size", fixtureOCIOptions{badSize: true}, nexttrust.ErrReference}, {"wrong root annotation", fixtureOCIOptions{wrongRootBinding: true}, nexttrust.ErrReference},
		{"redirect", fixtureOCIOptions{redirect: true}, nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			f := buildCandidateFixture(t, candidateOptions{})
			reader, registry := newFixtureOCIReader(t, &f, c.opt)
			out, err := nexttrust.RunCandidateFixtureReplay(t.Context(), reader, &f.in, candidateBudget)
			if out != nil || err == nil || c.want != nil && !errors.Is(err, c.want) {
				t.Fatal(out, err)
			}
			_, _, other := registry.counts()
			if other != 0 {
				t.Fatal(other)
			}
		})
	}
}
func TestCandidateOCINoCrossRootSearchOrOversizeBlob(t *testing.T) {
	t.Parallel()
	f := buildCandidateFixture(t, candidateOptions{})
	reader, registry := newFixtureOCIReader(t, &f, fixtureOCIOptions{})
	if _, err := reader.ReadExactObject(t.Context(), &f.in.Grant, f.in.Genesis.Object, limit); !errors.Is(err, nexttrust.ErrFixtureObjectMissing) {
		t.Fatal(err)
	}
	m, b, other := registry.counts()
	if m != 1 || b != 0 || other != 0 {
		t.Fatal(m, b, other)
	}
	if _, err := reader.ReadExactObject(t.Context(), &f.in.Root, f.in.Genesis.Object, 1); !errors.Is(err, nextwire.ErrPayloadBudget) {
		t.Fatal(err)
	}
	m, b, other = registry.counts()
	if m != 2 || b != 0 || other != 0 {
		t.Fatal(m, b, other)
	}
	wrong := f.in.Root
	wrong.Placement = nexttrust.CandidateFixtureData
	if _, err := reader.ReadExactObject(t.Context(), &wrong, f.in.Genesis.Object, limit); !errors.Is(err, nexttrust.ErrFixtureObjectMissing) {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := reader.ReadExactObject(ctx, &f.in.Root, f.in.Genesis.Object, limit); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	m, b, other = registry.counts()
	if m != 2 || b != 0 || other != 0 {
		t.Fatal(m, b, other)
	}
}

func TestCandidateOCIObjectIDIsTheBlobDigest(t *testing.T) {
	t.Parallel()
	raw := []byte("public synthetic object")
	id := nextwire.ObjectID(sha256.Sum256(raw))
	other := id
	other[0] ^= 1
	bundle := nexttrust.CandidateFixtureBundle{Role: nexttrust.CandidateFixtureCommitRoot, Owner: nextwire.RecordRef{Statement: nextwire.StatementID{1}}, Objects: [][]byte{raw}}
	_, locs, err := nexttrust.BuildCandidateFixtureReader([]nexttrust.CandidateFixtureBundle{bundle}, nexttrust.CandidateFixtureReaderBudget{MaxRoots: 1, MaxObjects: 1, MaxBytes: 1024})
	if err != nil {
		t.Fatal(err)
	}
	open := func(index []byte, annotated bool) (*nexttrust.CandidateFixtureOCIReader, *nexttrust.CandidateFixtureLocator, *fixtureOCIRegistry) {
		loc := locs[0]
		loc.Manifest = nexttrust.CandidateFixtureManifestID(sha256.Sum256(index))
		m := fixtureOCIManifest(&loc)
		d := fixtureOCIObject(raw)
		if annotated {
			d.Annotations = map[string]string{"enbu.fixture.object": hex.EncodeToString(other[:])}
		}
		m.Layers = []ocispec.Descriptor{d}
		manifest, err := json.Marshal(m)
		if err != nil {
			t.Fatal(err)
		}
		dgst := digest.FromBytes(manifest)
		prefix := "/v2/" + testDataRepo
		registry := &fixtureOCIRegistry{responses: map[string]fixtureOCIResponse{
			prefix + "/manifests/" + dgst.String():                {body: manifest, media: ocispec.MediaTypeImageManifest, digest: dgst},
			prefix + "/blobs/sha256:" + hex.EncodeToString(id[:]): {body: raw, media: d.MediaType, digest: d.Digest},
		}}
		srv := httptest.NewServer(registry)
		t.Cleanup(srv.Close)
		reader, err := nextfixtureoci.NewLocalReader(strings.TrimPrefix(srv.URL, "http://"), testControlRepo, testDataRepo, []nexttrust.CandidateOCIRootBinding{{Locator: loc, Manifest: nexttrust.CandidateOCIManifestID(sha256.Sum256(manifest))}}, nexttrust.CandidateOCIBudget{MaxRoots: 1, MaxManifestBytes: 4096, MaxObjectsPerRoot: 1})
		if err != nil {
			t.Fatal(err)
		}
		return reader, &loc, registry
	}
	index := fixtureEncode(t, []any{[]any{id, uint64(len(raw))}})
	reader, loc, registry := open(index, false)
	if wire, err := reader.ReadExactObject(t.Context(), loc, id, limit); err != nil || !bytes.Equal(wire, raw) {
		t.Fatal(wire, err)
	}
	if _, err := reader.ReadExactObject(t.Context(), loc, other, limit); !errors.Is(err, nexttrust.ErrFixtureObjectMissing) {
		t.Fatal(err)
	}
	if wire, err := reader.ReadObjectWithoutOwnership(t.Context(), nexttrust.CandidateFixtureData, id, int64(len(raw)), limit); err != nil || !bytes.Equal(wire, raw) {
		t.Fatal(wire, err)
	}
	if _, err := reader.ReadObjectWithoutOwnership(t.Context(), nexttrust.CandidateFixtureData, id, int64(len(raw)), len(raw)-1); !errors.Is(err, nextwire.ErrPayloadBudget) {
		t.Fatal(err)
	}
	if m, b, unexpected := registry.counts(); m != 2 || b != 2 || unexpected != 0 {
		t.Fatal(m, b, unexpected)
	}
	// An index that names another object, or a layer that claims a second
	// name for its blob, is refused before any blob is read.
	reader, loc, registry = open(fixtureEncode(t, []any{[]any{other, uint64(len(raw))}}), false)
	if _, err := reader.ReadExactObject(t.Context(), loc, other, limit); !errors.Is(err, nexttrust.ErrReference) {
		t.Fatal(err)
	}
	if _, b, _ := registry.counts(); b != 0 {
		t.Fatal(b)
	}
	reader, loc, _ = open(index, true)
	if _, err := reader.ReadExactObject(t.Context(), loc, id, limit); !errors.Is(err, artifact.ErrInvalid) {
		t.Fatal(err)
	}
}

func TestLocalReaderRefusesRemoteHosts(t *testing.T) {
	t.Parallel()
	if _, err := nextfixtureoci.NewLocalReader("ghcr.io:443", testControlRepo, testDataRepo, nil, nexttrust.CandidateOCIBudget{MaxRoots: 1, MaxManifestBytes: 4096, MaxObjectsPerRoot: 1}); !errors.Is(err, artifact.ErrInvalid) {
		t.Fatal(err)
	}
}
func TestCandidateOCILocalActual1000DeviceRead(t *testing.T) {
	t.Parallel()
	f := buildMultiFixture(t, multiFixtureOptions{depth: 5, indexed: true, count: 1000})
	budget := candidateBudget
	budget.Payload.MaxBytes = 1 << 20
	reader, registry := newFixtureOCIReader(t, &f, fixtureOCIOptions{})
	want, err := nexttrust.RunCandidateFixtureReplay(t.Context(), f.reader, &f.in, budget)
	if err != nil {
		t.Fatal(err)
	}
	out, err := nexttrust.RunCandidateFixtureReplay(t.Context(), reader, &f.in, budget)
	if err != nil || out == nil || out.ViewDigest != want.ViewDigest || out.BootstrapRosterPages != 16 || out.RoleRosterPages != 2 || out.ReaderHPKEOpens != 5 || out.RoleTreeObjects != 10 || out.IndexedPathLoads != 1 || out.IndexedPathPageLoads != 2 {
		t.Fatal(out, err)
	}
	m, b, other := registry.counts()
	if m != 6 || b > 49 || b == 0 || other != 0 {
		t.Fatal(m, b, other)
	}
	t.Logf("1000-device synthetic operation: %d exact manifest GETs, %d exact blob GETs", m, b)
}
