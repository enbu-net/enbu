package nexttrust_test

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/nextfixtureoci"
	"github.com/enbu-net/enbu/pkg/artifact/nextrepo"
	"github.com/enbu-net/enbu/pkg/artifact/nexttrust"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
)

type boundedTestContext struct {
	first   actualCutAuthorFixture
	bundles []nexttrust.CandidateFixtureBundle
	input   nexttrust.CandidateFixtureSequenceInput
	b       nexttrust.CandidateBoundedAuthorBudget
}

func newBoundedTestContext(t *testing.T, maxCuts int) *boundedTestContext {
	t.Helper()
	return newBoundedTestContextMode(t, maxCuts, false)
}
func newBoundedTestContextMode(t *testing.T, maxCuts int, positional bool) *boundedTestContext {
	t.Helper()
	first := buildActualCutAuthorMode(t, false, positional)
	cut, err := nextrepo.PrepareCandidateFirstCut(t.Context(), first.source, &first.input, first.device.signer, first.budget)
	if err != nil {
		t.Fatal(err)
	}
	bundles := append(append([]nexttrust.CandidateFixtureBundle{}, first.bundles...), cut.Bundles...)
	input := nexttrust.CandidateFixtureSequenceInput{Initial: first.input.Initial, InitialCoverage: first.input.InitialCoverage, Epochs: []nexttrust.CandidateFixtureEpoch{{Commits: []nexttrust.CandidateFixtureLocator{first.creation.Locator}, Cut: cut.Cut}}}
	b := nexttrust.CandidateBoundedAuthorBudget{Sequence: nexttrust.CandidateBoundedBudget{Fixture: first.budget.Fixture, MaxCuts: maxCuts, MaxHistoryBytes: 8 << 20}, MaxMaterialBytes: 1024, MaxChunks: 2, MaxPlanBytes: 16 << 20}
	return &boundedTestContext{first: first, bundles: bundles, input: input, b: b}
}
func TestCandidateBoundedActualAuthorThirdAndFourthCut(t *testing.T) {
	t.Parallel()
	f := newBoundedTestContext(t, 4)
	ctx := t.Context()
	version := f.first.creation.Version
	for seq := 2; seq <= 4; seq++ {
		source, _, err := nexttrust.BuildCandidateFixtureReader(f.bundles, nexttrust.CandidateFixtureReaderBudget{MaxRoots: 21, MaxObjects: 256, MaxBytes: 32 << 20})
		if err != nil {
			t.Fatal(err)
		}
		req := &nexttrust.CandidateUpdateInput{Expected: version, Value: nexttrust.CandidateCreationInput{Metadata: nextwire.Metadata{Name: "bounded actual", MediaType: "application/octet-stream", Merge: nextwire.MergeOpaque, Tags: []string{}, Annotations: map[string]string{}}, Data: []byte(fmt.Sprintf("cut-%d", seq))}}
		update, err := nextrepo.PrepareCandidateBoundedUpdate(ctx, source, &f.input, f.first.device.signer, req, &f.b)
		if err != nil {
			t.Fatal(seq, err)
		}
		f.bundles = append(f.bundles, update.Bundle)
		source, _, err = nexttrust.BuildCandidateFixtureReader(f.bundles, nexttrust.CandidateFixtureReaderBudget{MaxRoots: 21, MaxObjects: 256, MaxBytes: 32 << 20})
		if err != nil {
			t.Fatal(err)
		}
		cut, err := nextrepo.PrepareCandidateBoundedCut(ctx, source, &f.input, &update.Locator, f.first.device.signer, &f.b)
		if err != nil {
			t.Fatal(seq, err)
		}
		f.bundles = append(f.bundles, cut.Bundles...)
		f.input.Epochs = append(f.input.Epochs, nexttrust.CandidateFixtureEpoch{Commits: []nexttrust.CandidateFixtureLocator{update.Locator}, Cut: cut.Cut})
		version = update.Version
	}
	source, _, err := nexttrust.BuildCandidateFixtureReader(f.bundles, nexttrust.CandidateFixtureReaderBudget{MaxRoots: 21, MaxObjects: 256, MaxBytes: 32 << 20})
	if err != nil {
		t.Fatal(err)
	}
	got, err := nexttrust.CheckCandidateBoundedSequence(ctx, source, &f.input, []uint64{1, 4}, f.b.Sequence)
	checkBoundedObservation(t, f, &f.input, got, err, 4)
	if got.Material[1].Version != version {
		t.Fatal(got.Material)
	}
	if _, err := nexttrust.CheckCandidateBoundedSequence(ctx, source, &f.input, []uint64{4, 4}, f.b.Sequence); !errors.Is(err, artifact.ErrInvalid) {
		t.Fatal(err)
	}
	b := f.b.Sequence
	b.MaxCuts = 3
	if _, err := nexttrust.CheckCandidateBoundedSequence(ctx, source, &f.input, nil, b); !errors.Is(err, nextwire.ErrPayloadBudget) {
		t.Fatal(err)
	}
	b = f.b.Sequence
	b.MaxHistoryBytes = 1
	if _, err := nexttrust.CheckCandidateBoundedSequence(ctx, source, &f.input, nil, b); !errors.Is(err, nextwire.ErrPayloadBudget) {
		t.Fatal(err)
	}
	// Remove old carried page only in the final owned Snapshot. The
	// original introduction remains present but must not be searched.
	damaged := append([]nexttrust.CandidateFixtureBundle{}, f.bundles...)
	at := len(damaged) - 2
	objects := append([][]byte{}, damaged[at].Objects...)
	objects = append(objects[:2], objects[3:]...)
	damaged[at].Objects = objects
	reader, locs, err := nexttrust.BuildCandidateFixtureReader(damaged, nexttrust.CandidateFixtureReaderBudget{MaxRoots: 21, MaxObjects: 256, MaxBytes: 32 << 20})
	if err != nil {
		t.Fatal(err)
	}
	input := f.input
	input.Epochs = append([]nexttrust.CandidateFixtureEpoch{}, f.input.Epochs...)
	input.Epochs[3].Cut.Snapshot = locs[at]
	if got, err := nexttrust.CheckCandidateBoundedSequence(ctx, reader, &input, nil, f.b.Sequence); got != nil || !errors.Is(err, nexttrust.ErrFixtureObjectMissing) {
		t.Fatal(got, err)
	}
}
func checkBoundedObservation(t *testing.T, f *boundedTestContext, in *nexttrust.CandidateFixtureSequenceInput, got *nexttrust.CandidateBoundedObservation, err error, n int) {
	t.Helper()
	if err != nil || got == nil || len(got.History) != n || got.Anchor != in.Epochs[n-1].Cut.Anchor.Owner {
		t.Fatal(got, err)
	}
	for i := range got.History {
		h := &got.History[i]
		under := in.Initial.Anchor.Owner
		if i > 0 {
			under = in.Epochs[i-1].Cut.Anchor.Owner
		}
		if h.Sequence != uint64(i+1) || h.Term != 1 || h.Under != under || h.Commit != in.Epochs[i].Commits[0].Owner.Statement ||
			h.Artifact != f.first.creation.Version.Artifact || h.Author != in.Initial.Device || h.Operation != nexttrust.CandidateHistorySet {
			t.Fatal(i, h)
		}
	}
	if len(got.Material) == 0 || got.Material[0].Digest != nextwire.Digest(sha256.Sum256(f.first.data)) {
		t.Fatal(got.Material)
	}
	if n > 1 && (len(got.Material) != 2 || got.Material[1].Digest != nextwire.Digest(sha256.Sum256([]byte(fmt.Sprintf("cut-%d", n))))) {
		t.Fatal(got.Material)
	}
}

type boundedMeterWriter struct {
	http.ResponseWriter
	n int64
}

func (w *boundedMeterWriter) Write(p []byte) (int, error) {
	n, err := w.ResponseWriter.Write(p)
	w.n += int64(n)
	return n, err
}

type boundedMeterRegistry struct {
	r     *fixturePublishingRegistry
	mu    sync.Mutex
	bytes int64
}

func (m *boundedMeterRegistry) ServeHTTP(w http.ResponseWriter, req *http.Request) {
	if req.Method != http.MethodGet {
		m.r.ServeHTTP(w, req)
		return
	}
	out := &boundedMeterWriter{ResponseWriter: w}
	m.r.ServeHTTP(out, req)
	m.mu.Lock()
	m.bytes += out.n
	m.mu.Unlock()
}
func (m *boundedMeterRegistry) getBytes() int64 { m.mu.Lock(); defer m.mu.Unlock(); return m.bytes }

// Preseeded actual signed/encrypted 60-Cut fixture, not 60 member
// admissions. Fresh actual local HTTP proof uses one operation per
// prefix. Fixture authoring uses test-only incremental verified state.
func TestCandidateBoundedSixtyCutLocalOCIReadGrowth(t *testing.T) {
	t.Parallel()
	f := newBoundedTestContext(t, 64)
	ctx := t.Context()
	all, err := nexttrust.BuildCandidateBoundedFixtureForTest(ctx, f.bundles, &f.input, f.first.device.signer, 60, &f.b)
	if err != nil {
		t.Fatal(err)
	}
	_, locs, err := nexttrust.BuildCandidateFixtureReader(all.Bundles, nexttrust.CandidateFixtureReaderBudget{MaxRoots: 245, MaxObjects: 8192, MaxBytes: 64 << 20})
	if err != nil {
		t.Fatal(err)
	}
	m := &boundedMeterRegistry{r: newPublishingRegistry()}
	srv := httptest.NewServer(m)
	t.Cleanup(srv.Close)
	host := strings.TrimPrefix(srv.URL, "http://")
	pub, err := nextfixtureoci.NewLocalFixturePublisher(host, testControlRepo, testDataRepo)
	if err != nil {
		t.Fatal(err)
	}
	pb := publicationBudget(245, nextfixtureoci.ReuseUploadedBlobInOperation)
	// Exact ordered immutable data/Coverage/Anchor for every cut.
	ordered := append([]nexttrust.CandidateFixtureBundle{}, all.Bundles[:6]...)
	ll := append([]nexttrust.CandidateFixtureLocator{}, locs[:6]...)
	for seq := 1; seq <= 60; seq++ {
		start := 6 + 4*(seq-1)
		if seq > 1 {
			ordered = append(ordered, all.Bundles[start-1])
			ll = append(ll, locs[start-1])
		}
		for _, i := range []int{start + 1, start + 2, start} {
			ordered = append(ordered, all.Bundles[i])
			ll = append(ll, locs[i])
		}
	}
	if len(ordered) != 245 {
		t.Fatal(len(ordered))
	}
	published, err := pub.Publish(ctx, ordered, ll, pb)
	if err != nil {
		t.Fatal(err)
	}
	for _, n := range []int{1, 8, 32, 60} {
		in := all.Sequence
		in.Epochs = in.Epochs[:n]
		reader, err := nextfixtureoci.NewLocalReader(host, testControlRepo, testDataRepo, published.Bindings[:5+4*n], pb.Roots)
		if err != nil {
			t.Fatal(err)
		}
		m0, b0, _ := m.r.counts()
		bytes0 := m.getBytes()
		at := []uint64{1}
		if n > 1 {
			at = append(at, uint64(n))
		}
		got, err := nexttrust.CheckCandidateBoundedSequence(ctx, reader, &in, at, f.b.Sequence)
		checkBoundedObservation(t, f, &in, got, err, n)
		m1, b1, other := m.r.counts()
		if other != 0 || m1-m0 > 5+4*n || b1-b0 > 14+8*n {
			t.Fatal(n, m1-m0, b1-b0, other)
		}
		t.Logf("fresh retained proof %d actual Cuts: GET manifest=%d blob=%d response bytes=%d", n, m1-m0, b1-b0, m.getBytes()-bytes0)
		if n > 1 {
			measureIncrementalBounded(t, f, &in, host, published.Bindings, pb.Roots, m)
		}
	}
}
