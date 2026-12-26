package nexttrust_test

import (
	"bytes"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/nextfixtureoci"
	"github.com/enbu-net/enbu/pkg/artifact/nextrepo"
	"github.com/enbu-net/enbu/pkg/artifact/nexttrust"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
	"github.com/fxamacker/cbor/v2"
	"github.com/opencontainers/go-digest"
)

type pathOverlapHTTP struct {
	r                *fixtureOCIRegistry
	nodes            map[string]bool
	mu               sync.Mutex
	active, max      int
	target, arrivals int
	gates            []chan struct{}
	timeout          bool
}

func (h *pathOverlapHTTP) ServeHTTP(w http.ResponseWriter, req *http.Request) {
	if h.nodes[req.URL.Path] {
		h.mu.Lock()
		h.active++
		h.max = max(h.max, h.active)
		group := h.arrivals / h.target
		for group >= len(h.gates) {
			h.gates = append(h.gates, make(chan struct{}))
		}
		gate := h.gates[group]
		h.arrivals++
		if h.arrivals%h.target == 0 {
			close(gate)
		}
		h.mu.Unlock()
		defer func() { h.mu.Lock(); h.active--; h.mu.Unlock() }()
		timer := time.NewTimer(3 * time.Second)
		defer timer.Stop()
		select {
		case <-gate:
		case <-timer.C:
			h.mu.Lock()
			h.timeout = true
			h.mu.Unlock()
			http.Error(w, "batch overlap timeout", http.StatusGatewayTimeout)
			return
		case <-req.Context().Done():
			return
		}
	}
	h.r.ServeHTTP(w, req)
}

func TestCandidatePositionalActualHTTPBatch(t *testing.T) {
	t.Parallel()
	for _, count := range []int{128, 1000} {
		t.Run(fmt.Sprint(count), func(t *testing.T) { t.Parallel(); checkPositionalHTTPBatch(t, count) })
	}
}
func checkPositionalHTTPBatch(t *testing.T, count int) {
	t.Helper()
	f := buildMultiFixture(t, multiFixtureOptions{depth: 5, count: count, positional: true})
	budget := candidateBudget
	if count == 1000 {
		// Same explicit total plaintext roster budget as the existing 1000-person fixture.
		budget.Payload.MaxBytes = 1 << 20
	}
	want, err := nexttrust.RunCandidateFixtureReplay(t.Context(), f.reader, &f.in, budget)
	if err != nil || want == nil || want.IndexedPathBatches != 2 || want.ReaderHPKEOpens != 5 {
		t.Fatal(want, err)
	}
	registry, bindings := fixtureOCIRegistryFor(t, &f, fixtureOCIOptions{})
	nodes := map[string]bool{}
	for _, raw := range f.bundles[2].Objects {
		p, _, err := nextwire.DecodePack(raw, limit)
		if err == nil && p.Content == nextwire.TreeNode {
			nodes["/v2/"+testControlRepo+"/blobs/"+digest.FromBytes(raw).String()] = true
		}
	}
	h := &pathOverlapHTTP{r: registry, nodes: nodes, target: 4}
	srv := httptest.NewServer(h)
	defer srv.Close()
	reader, err := nextfixtureoci.NewLocalReader(strings.TrimPrefix(srv.URL, "http://"), testControlRepo, testDataRepo, bindings, nexttrust.CandidateOCIBudget{MaxRoots: 16, MaxManifestBytes: 8 << 20, MaxObjectsPerRoot: 4096})
	if err != nil {
		t.Fatal(err)
	}
	got, err := nexttrust.RunCandidateFixtureReplay(t.Context(), reader, &f.in, budget)
	if err != nil || got == nil || got.ViewDigest != want.ViewDigest || got.IndexedPathBatches != 2 || got.IndexedPathPageLoads != 2 {
		t.Fatal(got, err)
	}
	h.mu.Lock()
	peak, timedOut, arrivals := h.max, h.timeout, h.arrivals
	h.mu.Unlock()
	if peak < 4 || arrivals != 8 || timedOut {
		t.Fatal("both complete four-node HTTP batches must overlap", peak, arrivals, timedOut)
	}
	m, b, o := registry.counts()
	if o != 0 || m != len(f.bundles)-1 {
		t.Fatal("unexpected requests", m, b, o)
	}
	t.Logf("actual depth5 %d-person local OCI selected path: %d internal-node batches, max %d overlapping HTTP node requests, manifest/blob GET=%d/%d", count, got.IndexedPathBatches, peak, m, b)
	// Exact same fixture and fresh separate OCI session, not a different
	// membership/roster workload or warm manifest-cache comparison.
	directReader, directRegistry := newFixtureOCIReader(t, &f, fixtureOCIOptions{})
	directInput := f.in
	directInput.PathMode = nexttrust.CandidateFixtureDirectPath
	direct, err := nexttrust.RunCandidateFixtureReplay(t.Context(), directReader, &directInput, budget)
	if err != nil || direct == nil || direct.ViewDigest != got.ViewDigest || direct.ReaderHPKEOpens != got.ReaderHPKEOpens || direct.IndexedPathBatches != 0 {
		t.Fatal(direct, err)
	}
	dm, db, other := directRegistry.counts()
	if other != 0 || dm != m || db+3 != b {
		t.Fatal("unexpected exact same-fixture request difference", dm, db, m, b, other)
	}
	t.Logf("same exact cold positional vs explicit direct: manifest GET%d→%d; blob GET%d→%d (+one index and two selected pages), internal node reads concurrent vs sequential; no production RTT inference", dm, m, db, b)
}

func TestCandidatePositionalRejectsMissingAndWrongHints(t *testing.T) {
	t.Parallel()
	for _, opt := range []multiFixtureOptions{
		{depth: 2, positional: true, wrongHint: true}, {depth: 2, positional: true, missingHint: true},
		{depth: 2, positional: true, wrongPageRoot: true}, {depth: 5, count: 128, positional: true, missingPathPage: true},
	} {
		f := buildMultiFixture(t, opt)
		if got, err := nexttrust.RunCandidateFixtureReplay(t.Context(), f.reader, &f.in, candidateBudget); got != nil || err == nil {
			t.Fatal("malformed positional accepted", opt, got, err)
		}
		f.in.PathMode = nexttrust.CandidateFixtureDirectPath
		if got, err := nexttrust.RunCandidateFixtureReplay(t.Context(), f.reader, &f.in, candidateBudget); got == nil || err != nil {
			t.Fatal("explicit direct control should still pass", opt, err)
		}
	}
	// Actual verified old sparse profile is not accepted as positional CDDL.
	f := buildMultiFixture(t, multiFixtureOptions{depth: 3, indexed: true})
	f.in.PathMode = nexttrust.CandidateFixturePositionalIndexedPath
	if got, err := nexttrust.RunCandidateFixtureReplay(t.Context(), f.reader, &f.in, candidateBudget); got != nil || !errors.Is(err, artifact.ErrInvalid) {
		t.Fatal(got, err)
	}
}
func TestCandidatePositionalAuthoredGenesisActualPublication(t *testing.T) {
	t.Parallel()
	device, pair := fixtureDevice(t)
	b := nextrepo.CandidateGenesisBudget{RecordBytes: limit, PackBytes: limit, TotalBytes: 8 << 20, Payload: replayPayloadBudget, PositionalPath: true}
	plan, err := nextrepo.PrepareCandidateGenesis(t.Context(), device.signer, pair.PublicKey, "synthetic positional owner", b)
	if err != nil || plan == nil || plan.PathMode != nexttrust.CandidateFixturePositionalIndexedPath {
		t.Fatal(plan, err)
	}
	_, locs, err := nexttrust.BuildCandidateFixtureReader(plan.Bundles, nexttrust.CandidateFixtureReaderBudget{MaxRoots: 5, MaxObjects: 32, MaxBytes: 8 << 20})
	if err != nil {
		t.Fatal(err)
	}
	registry := newPublishingRegistry()
	pub, host := useFixturePublisher(t, registry)
	pb := publicationBudget(5, nextfixtureoci.ReuseUploadedBlobInOperation)
	receipt, err := pub.Publish(t.Context(), plan.Bundles, locs, pb)
	if err != nil || receipt == nil {
		t.Fatal(receipt, err)
	}
	reader, err := nextfixtureoci.NewLocalReader(host, testControlRepo, testDataRepo, receipt.Bindings, pb.Roots)
	if err != nil {
		t.Fatal(err)
	}
	in := &nexttrust.CandidateFixtureInput{Genesis: plan.Genesis, Root: plan.Root, Grant: plan.Grant, Anchor: plan.Anchor, Snapshot: plan.Snapshot, Device: plan.Device, Identity: pair.Identity, PathMode: plan.PathMode}
	observed, err := nexttrust.CheckCandidateGenesis(t.Context(), reader, in, &plan.Coverage, candidateBudget)
	if err != nil || observed == nil || !observed.EmptySnapshot || !observed.EmptyHistory || !observed.EmptyCoverage {
		t.Fatal(observed, err)
	}
	got, err := nexttrust.RunCandidateFixtureReplay(t.Context(), reader, in, candidateBudget)
	if err != nil || got == nil || got.IndexedPathLoads != 1 || got.IndexedPathPageLoads != 1 || got.IndexedPathBatches != 0 || got.ReaderHPKEOpens != 1 {
		t.Fatal(got, err)
	}
	t.Logf("actual authored positional genesis: %d control objects; one exact root page, zero interior batches, one HPKE open, empty Snapshot/Coverage/history", len(plan.Bundles[2].Objects))
}

func TestCandidatePositionalActualHTTPMissingCorrupt(t *testing.T) {
	t.Parallel()
	f := buildMultiFixture(t, multiFixtureOptions{depth: 5, count: 128, positional: true})
	target := ""
	// The selected reader occupies leaf127. Its level1 node is index31.
	for _, raw := range f.bundles[2].Objects {
		p, _, err := nextwire.DecodePack(raw, limit)
		if err != nil || p.Content != nextwire.TreeNode {
			continue
		}
		var fields []cbor.RawMessage
		if err = artifact.DecodeBounded(p.Payload, &fields, limit); err != nil || len(fields) < 3 {
			t.Fatal(err)
		}
		var level, index uint64
		if err = cbor.Unmarshal(fields[1], &level); err != nil {
			t.Fatal(err)
		}
		if err = cbor.Unmarshal(fields[2], &index); err != nil {
			t.Fatal(err)
		}
		if level == 1 && index == 31 {
			target = "/v2/" + testControlRepo + "/blobs/" + digest.FromBytes(raw).String()
			break
		}
	}
	if target == "" {
		t.Fatal("actual selected node fixture missing")
	}
	for _, corrupt := range []bool{false, true} {
		registry, bindings := fixtureOCIRegistryFor(t, &f, fixtureOCIOptions{})
		if corrupt {
			r := registry.responses[target]
			r.body = bytes.Clone(r.body)
			r.body[0] ^= 1
			registry.responses[target] = r
		} else {
			delete(registry.responses, target)
		}
		srv := httptest.NewServer(registry)
		reader, err := nextfixtureoci.NewLocalReader(strings.TrimPrefix(srv.URL, "http://"), testControlRepo, testDataRepo, bindings, nexttrust.CandidateOCIBudget{MaxRoots: 16, MaxManifestBytes: 8 << 20, MaxObjectsPerRoot: 4096})
		if err != nil {
			srv.Close()
			t.Fatal(err)
		}
		got, err := nexttrust.RunCandidateFixtureReplay(t.Context(), reader, &f.in, candidateBudget)
		srv.Close()
		if got != nil || err == nil {
			t.Fatal("missing/corrupt path object accepted", corrupt, got, err)
		}
		m, b, o := registry.counts()
		if o != 0 || m != 3 {
			t.Fatal("unexpected request after refusal", m, b, o)
		}
		t.Logf("actual selected path corrupt=%v rejected; manifest/blob GET=%d/%d, no writes", corrupt, m, b)
	}
}
