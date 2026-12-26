//go:build enbu_next_candidate

package nextcandidate_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"maps"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"

	agefile "filippo.io/age"
	"github.com/enbu-net/enbu/pkg/age"
	"github.com/enbu-net/enbu/pkg/artifact/nextfixtureoci"
	"github.com/enbu-net/enbu/pkg/artifact/nextissuancelocal"
	"github.com/enbu-net/enbu/pkg/artifact/nextpinlocal"
	"github.com/enbu-net/enbu/pkg/artifact/nextrepo"
	"github.com/enbu-net/enbu/pkg/artifact/nexttrust"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
	"github.com/enbu-net/enbu/pkg/signing"
	"github.com/opencontainers/go-digest"
)

const recordLimit = 1 << 20
const controlRepo = "candidate-control"
const dataRepo = "candidate-data"

type localObject struct {
	raw    []byte
	media  string
	digest digest.Digest
}
type taggedRegistry struct {
	mu                       sync.Mutex
	objects                  map[string]localObject
	writes                   int
	manifestReads, blobReads int
	writable                 bool
	pending                  map[string]string
	serial                   int
	dropNextBlob             bool
	accepted                 int
}

func (r *taggedRegistry) ServeHTTP(w http.ResponseWriter, req *http.Request) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if req.Method != http.MethodGet {
		r.writes++
		if r.writable {
			r.writeHTTP(w, req)
			return
		}
		http.Error(w, "read only", http.StatusMethodNotAllowed)
		return
	}
	if strings.Contains(req.URL.Path, "/manifests/") {
		r.manifestReads++
	} else if strings.Contains(req.URL.Path, "/blobs/") {
		r.blobReads++
	}
	o, ok := r.objects[req.URL.Path]
	if !ok {
		http.NotFound(w, req)
		return
	}
	w.Header().Set("Content-Type", o.media)
	w.Header().Set("Content-Length", strconv.Itoa(len(o.raw)))
	w.Header().Set("Docker-Content-Digest", o.digest.String())
	_, _ = w.Write(o.raw)
}

type taggedWorkspaceFixture struct {
	t        *testing.T
	r        *taggedRegistry
	host     string
	budget   nexttrust.CandidateFixtureBudget
	oci      nexttrust.CandidateOCIBudget
	bindings []nexttrust.CandidateOCIRootBinding
	routes   []nexttrust.CandidateDeltaControlBinding
	retained map[nextwire.ObjectID]nexttrust.CandidateFixtureLocator
}

func newTaggedWorkspaceFixture(t *testing.T) *taggedWorkspaceFixture {
	t.Helper()
	r := &taggedRegistry{objects: make(map[string]localObject)}
	s := httptest.NewServer(r)
	t.Cleanup(s.Close)
	return &taggedWorkspaceFixture{t: t, r: r, host: strings.TrimPrefix(s.URL, "http://"), budget: nexttrust.CandidateFixtureBudget{MaxRecordBytes: recordLimit, MaxPackBytes: recordLimit, MaxTreeDepth: 16, Payload: nextwire.PayloadBudget{MaxBytes: recordLimit, MaxItems: 4096}, Replay: nexttrust.ReplayBudget{MaxCommits: 64, MaxVersions: 128, MaxDependencies: 128}, Material: nexttrust.CandidateFixtureMaterialBudget{MaxRequests: 8, MaxChunks: 8, MaxFetchedBytes: 8 << 20, MaxPackBytes: recordLimit}}, oci: nexttrust.CandidateOCIBudget{MaxRoots: 32, MaxManifestBytes: recordLimit, MaxObjectsPerRoot: 128}, retained: make(map[nextwire.ObjectID]nexttrust.CandidateFixtureLocator)}
}

// Preseed exact actual standard OCI descriptor bytes from signed
// generated bundles. The top-level test is read-only; actual v4
// interrupted publication/recovery is exercised independently by the
// core service test, not inferred from this fixture.
func (f *taggedWorkspaceFixture) seed(bundles []nexttrust.CandidateFixtureBundle, locs []nexttrust.CandidateFixtureLocator) {
	f.t.Helper()
	f.r.mu.Lock()
	defer f.r.mu.Unlock()
	for i, loc := range locs {
		enc, err := nexttrust.EncodeCandidateOCIFixtureRoot(&bundles[i], &loc, f.oci)
		if err != nil {
			f.t.Fatal(err)
		}
		name := dataRepo
		if loc.Placement == nexttrust.CandidateFixtureControl {
			name = controlRepo
		}
		prefix := "/v2/" + name
		f.r.objects[prefix+"/manifests/"+enc.Manifest.Digest.String()] = localObject{enc.ManifestBytes, enc.Manifest.MediaType, enc.Manifest.Digest}
		for _, blob := range enc.Blobs {
			d := blob.Descriptor
			f.r.objects[prefix+"/blobs/"+d.Digest.String()] = localObject{blob.Bytes, d.MediaType, d.Digest}
		}
		f.bindings = append(f.bindings, enc.Binding)
	}
}
func (f *taggedWorkspaceFixture) source() *nexttrust.CandidateFixtureOCIReader {
	f.t.Helper()
	r, err := nextfixtureoci.NewLocalReader(f.host, controlRepo, dataRepo, f.bindings, f.oci)
	if err != nil {
		f.t.Fatal(err)
	}
	return r
}
func (f *taggedWorkspaceFixture) delta() *nexttrust.CandidateDeltaFixtureReader {
	f.t.Helper()
	n := 0
	for _, r := range f.routes {
		n += len(r.Retained)
	}
	d, err := nexttrust.NewCandidateDeltaFixtureReader(f.source(), f.routes, n)
	if err != nil {
		f.t.Fatal(err)
	}
	return d
}
func (f *taggedWorkspaceFixture) bindControl(bundle *nexttrust.CandidateFixtureBundle, loc nexttrust.CandidateFixtureLocator) {
	routes := make(map[nextwire.ObjectID]nexttrust.CandidateFixtureLocator, len(f.retained))
	maps.Copy(routes, f.retained)
	for _, raw := range bundle.Objects {
		id := nextwire.ObjectID(sha256.Sum256(raw))
		delete(routes, id)
		f.retained[id] = loc
	}
	f.routes = append(f.routes, nexttrust.CandidateDeltaControlBinding{Full: loc, Owned: loc, Retained: routes})
}
func device(t *testing.T, marker byte) (signing.Signer, *age.KeyPair) {
	t.Helper()
	pair, err := age.GenerateKeyPair()
	if err != nil {
		t.Fatal(err)
	}
	s, err := signing.NewSoftwareSigner(bytes.Repeat([]byte{marker}, signing.SoftwareSeedSize))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s, pair
}
func (f *taggedWorkspaceFixture) join(g *nextrepo.CandidateGenesisPlan, marker byte) nexttrust.CandidateReaderApproval {
	f.t.Helper()
	s, p := device(f.t, marker)
	j, err := nextrepo.PrepareCandidateJoinRequest(f.t.Context(), &nexttrust.CandidateJoinAuthority{Genesis: g.Genesis, Grant: g.Grant.Owner, RootWire: g.Bundles[0].Objects[0], GrantWire: g.Bundles[1].Objects[0], AuthorityCard: g.Bundles[1].Objects[1]}, s, p.PublicKey, "synthetic member", f.budget)
	if err != nil {
		f.t.Fatal(err)
	}
	f.seed([]nexttrust.CandidateFixtureBundle{j.Bundle}, []nexttrust.CandidateFixtureLocator{j.Locator})
	return nexttrust.CandidateReaderApproval{Join: j.Locator, ExpectedDevice: j.Device, ExpectedNonce: j.Nonce, Name: "synthetic member"}
}
func (f *taggedWorkspaceFixture) seedCut(p *nexttrust.CandidateCutPlan) {
	f.seed(p.Bundles, []nexttrust.CandidateFixtureLocator{p.Cut.Anchor, p.Cut.Snapshot, p.Cut.Coverage})
	f.bindControl(&p.Bundles[0], p.Cut.Anchor)
}
func TestCandidateTaggedPortsActualSamePersonState(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	f := newTaggedWorkspaceFixture(t)
	s, p := device(t, 1)
	g, err := nextrepo.PrepareCandidateGenesis(ctx, s, p.PublicKey, "synthetic owner", nextrepo.CandidateGenesisBudget{RecordBytes: recordLimit, PackBytes: recordLimit, TotalBytes: 8 << 20, Payload: f.budget.Payload})
	if err != nil {
		t.Fatal(err)
	}
	initial := &nexttrust.CandidateFixtureInput{Genesis: g.Genesis, Root: g.Root, Grant: g.Grant, Anchor: g.Anchor, Snapshot: g.Snapshot, Device: g.Device, Identity: p.Identity}
	f.seed(g.Bundles, []nexttrust.CandidateFixtureLocator{g.Root, g.Grant, g.Anchor, g.Snapshot, g.Coverage})
	f.bindControl(&g.Bundles[2], g.Anchor)
	gen, err := nexttrust.VerifyCandidateScaleGenesisAuthority(ctx, f.source(), initial, &g.Coverage, f.budget)
	if err != nil {
		t.Fatal(err)
	}
	genPin, err := nexttrust.VerifyCandidateGenesisPin(ctx, f.source(), initial, &g.Coverage, f.budget)
	if err != nil {
		t.Fatal(err)
	}
	store, err := nextpinlocal.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = store.Close() }()
	if _, err = store.Commit(ctx, genPin, 0); err != nil {
		t.Fatal(err)
	}
	mem, _, err := nexttrust.BuildCandidateFixtureReader(g.Bundles, nexttrust.CandidateFixtureReaderBudget{MaxRoots: 5, MaxObjects: 64, MaxBytes: 8 << 20})
	if err != nil {
		t.Fatal(err)
	}
	created, err := nextrepo.PrepareCandidateCreation(ctx, mem, initial, s, &nexttrust.CandidateCreationInput{Metadata: nextwire.Metadata{Name: "synthetic artifact", MediaType: "application/octet-stream", Merge: nextwire.MergeOpaque, Tags: []string{}, Annotations: map[string]string{}}, Data: []byte("synthetic content")}, nexttrust.CandidateCreationBudget{Fixture: f.budget, MaxMaterialBytes: 8 << 20, MaxChunks: 4, MaxPlanBytes: 16 << 20})
	if err != nil {
		t.Fatal(err)
	}
	f.seed([]nexttrust.CandidateFixtureBundle{created.Bundle}, []nexttrust.CandidateFixtureLocator{created.Locator})
	reader := &nexttrust.CandidateScaleAdmissionInput{Approval: f.join(g, 2), Slot: 1, Person: nextwire.PersonID{2}, Commits: []nexttrust.CandidateFixtureLocator{created.Locator}}
	b := nexttrust.CandidateFirstCutBudget{Fixture: f.budget, MaxMaterialBytes: 8 << 20, MaxChunks: 4, MaxPlanBytes: 16 << 20}
	first, err := nextrepo.PrepareCandidateScaleAdmission(ctx, f.delta(), initial, gen, reader, s, b)
	if err != nil {
		t.Fatal(err)
	}
	f.seedCut(first)
	firstPin, prior, err := nexttrust.VerifyCandidatePublishedScaleAdmission(ctx, f.delta(), initial, gen, reader, &first.Cut, f.budget)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = store.Commit(ctx, firstPin, 1); err != nil {
		t.Fatal(err)
	}
	selection, err := nexttrust.SelectCandidateExistingDevice(ctx, f.delta(), initial, prior, reader.Approval.ExpectedDevice, f.budget)
	if err != nil {
		t.Fatal(err)
	}
	second := &nexttrust.CandidateScaleDeviceAdmissionInput{Admission: nexttrust.CandidateScaleAdmissionInput{Approval: f.join(g, 3), Slot: reader.Slot, Person: reader.Person}, Existing: *selection}
	plan, err := nextrepo.PrepareCandidateScaleDeviceAdmission(ctx, f.delta(), initial, prior, second, s, b)
	if err != nil {
		t.Fatal(err)
	}
	f.seedCut(plan)
	newPin, current, err := nexttrust.VerifyCandidatePublishedScaleDeviceAdmission(ctx, f.delta(), initial, prior, second, &plan.Cut, f.budget)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = store.Commit(ctx, newPin, 2); err != nil {
		t.Fatal(err)
	}
	svc, err := nextissuancelocal.NewMembership(store, f.host, controlRepo, dataRepo, f.bindings, nextfixtureoci.LocalFixturePublicationBudget{Roots: f.oci, MaxBlobBytes: recordLimit, MaxPublishedBytes: 16 << 20, Mode: nextfixtureoci.ReuseUploadedBlobInOperation})
	if err != nil {
		t.Fatal(err)
	}
	maxRoutes := 0
	for _, r := range f.routes {
		maxRoutes += len(r.Retained)
	}
	access := nextissuancelocal.ScaleWorkspaceAccess{Initial: initial, Prior: current, PriorRoutes: f.routes, MaxRoutes: maxRoutes}
	identity := func(_ context.Context) (*agefile.HybridIdentity, error) { return p.Identity, nil }
	session, err := nextissuancelocal.NewScaleStatusSession(svc, &access, f.budget, identity)
	if err != nil {
		t.Fatal(err)
	}
	status, err := session.Status(ctx)
	if err != nil || status.Verified.KeyGeneration != 3 || status.Verified.Pin.Sequence != 2 || status.LocalGeneration != 3 || len(status.Verified.Live) != 1 || status.Verified.Live[0] != created.Version || status.Verified.HistoryPages != 1 {
		t.Fatal(status, err)
	}
	access.Prior = prior
	stale, err := nextissuancelocal.NewScaleStatusSession(svc, &access, f.budget, identity)
	if err != nil {
		t.Fatal(err)
	}
	checkNextCandidateStatusPorts(t, session, stale, status)
	initialClean := *initial
	initialClean.Identity = nil
	witness := &nextissuancelocal.ScaleBootstrapWitness{Initial: initialClean, Coverage: g.Coverage, Steps: []nextissuancelocal.ScaleBootstrapStep{{Cut: first.Cut, Admission: reader}, {Cut: plan.Cut, DeviceAdmission: second}}, MaxRoutes: 256, MaxRetained: 128}
	checkColdBootstrapWitness(t, f, svc, store, witness, identity, status)
	// Unaccounted extra root is refused. A separately known request is
	// re-observed as an unapproved Join, never admitted by bootstrap.
	known := f.join(g, 4)
	extraSvc, err := nextissuancelocal.NewMembership(store, f.host, controlRepo, dataRepo, f.bindings, nextfixtureoci.LocalFixturePublicationBudget{Roots: f.oci, MaxBlobBytes: recordLimit, MaxPublishedBytes: 16 << 20, Mode: nextfixtureoci.ReuseUploadedBlobInOperation})
	if err != nil {
		t.Fatal(err)
	}
	if got, e := extraSvc.ReconstructScaleStatusSession(ctx, witness, f.budget, identity); got != nil || e == nil {
		t.Fatal("undeclared extra root accepted", e)
	}
	witness.KnownJoins = []nexttrust.CandidateFixtureLocator{known.Join}
	rebuilt, err := extraSvc.ReconstructScaleStatusSession(ctx, witness, f.budget, identity)
	if err != nil {
		t.Fatal(err)
	}
	if review, e := rebuilt.ReviewJoin(ctx, &known.Join); e != nil || review.Device != known.ExpectedDevice {
		t.Fatal(e)
	}

	if f.r.writes != 0 {
		t.Fatal("tagged app caused writes")
	}
}
