package nexttrust_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/nextfixtureoci"
	"github.com/enbu-net/enbu/pkg/artifact/nextissuancelocal"
	"github.com/enbu-net/enbu/pkg/artifact/nextpinlocal"
	"github.com/enbu-net/enbu/pkg/artifact/nexttrust"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
)

type incrementalServiceFixture struct {
	f            *boundedTestContext
	all          *nexttrust.CandidateBoundedFixtureForTest
	fault        *issuanceFaultRegistry
	pub          *nextfixtureoci.LocalFixturePublisher
	host, dir    string
	b            *nextfixtureoci.LocalFixturePublicationBudget
	full         []nexttrust.CandidateOCIRootBinding
	base         []nexttrust.CandidateOCIRootBinding
	minimal      []nexttrust.CandidateFixtureBundle
	prior, older *nexttrust.CandidatePinReceipt
}

func newIncrementalServiceFixtureMode(t *testing.T, positional bool) *incrementalServiceFixture {
	t.Helper()
	f := newBoundedTestContextMode(t, 8, positional)
	ctx := t.Context()
	all, err := nexttrust.BuildCandidateBoundedFixtureForTest(ctx, f.bundles, &f.input, f.first.device.signer, 3, &f.b)
	if err != nil {
		t.Fatal(err)
	}
	_, locs, err := nexttrust.BuildCandidateFixtureReader(all.Bundles, nexttrust.CandidateFixtureReaderBudget{MaxRoots: 17, MaxObjects: 256, MaxBytes: 32 << 20})
	if err != nil {
		t.Fatal(err)
	}
	fault := &issuanceFaultRegistry{r: newPublishingRegistry()}
	srv := httptest.NewServer(fault)
	t.Cleanup(srv.Close)
	host := strings.TrimPrefix(srv.URL, "http://")
	pub, err := nextfixtureoci.NewLocalFixturePublisher(host, testControlRepo, testDataRepo)
	if err != nil {
		t.Fatal(err)
	}
	b := publicationBudget(21, nextfixtureoci.ReuseUploadedBlobInOperation)
	published, err := pub.Publish(ctx, all.Bundles, locs, b)
	if err != nil {
		t.Fatal(err)
	}
	if positional {
		checkPositionalRetainedSequence(t, host, published.Bindings, b, &all.Sequence, f.b.Sequence.Fixture)
	}
	dir := t.TempDir()
	pin, err := nextpinlocal.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = pin.Close() }()
	reader, err := nextfixtureoci.NewLocalReader(host, testControlRepo, testDataRepo, published.Bindings[:6], b.Roots)
	if err != nil {
		t.Fatal(err)
	}
	g, err := nexttrust.VerifyCandidateGenesisPin(ctx, reader, &all.Sequence.Initial, &all.Sequence.InitialCoverage, f.b.Sequence.Fixture)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := pin.Commit(ctx, g, 0); err != nil {
		t.Fatal(err)
	}
	x := &incrementalServiceFixture{f: f, all: all, fault: fault, pub: pub, host: host, dir: dir, b: b, full: published.Bindings}
	for n := 1; n <= 3; n++ {
		prior, err := x.fullReceipt(ctx, n)
		if err != nil {
			t.Fatal(err)
		}
		if got, err := pin.Commit(ctx, prior, uint64(n)); err != nil || got.Value.Sequence != uint64(n) {
			t.Fatal(got, err)
		}
		x.older, x.prior = x.prior, prior
	}
	initial := &all.Sequence.Initial
	prev := all.Sequence.Epochs[2].Cut
	x.base = boundedBindings(t, published.Bindings, initial.Root, initial.Grant, initial.Anchor, prev.Anchor, prev.Snapshot, prev.Coverage)
	for i := range x.base {
		for j := range locs {
			if x.base[i].Locator == locs[j] {
				x.minimal = append(x.minimal, all.Bundles[j])
				break
			}
		}
	}
	return x
}
func (x *incrementalServiceFixture) fullReceipt(ctx context.Context, n int) (*nexttrust.CandidatePinReceipt, error) {
	in := x.all.Sequence
	in.Epochs = in.Epochs[:n]
	reader, err := nextfixtureoci.NewLocalReader(x.host, testControlRepo, testDataRepo, x.full[:5+4*n], x.b.Roots)
	if err != nil {
		return nil, err
	}
	return nexttrust.VerifyCandidateBoundedPin(ctx, reader, &in, x.f.b.Sequence)
}

func (x *incrementalServiceFixture) open(t *testing.T) (*nextpinlocal.Store, *nextissuancelocal.Service) {
	t.Helper()
	p, err := nextpinlocal.Open(x.dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = p.Close() })
	s, err := nextissuancelocal.New(p, x.host, testControlRepo, testDataRepo, x.base, *x.b)
	if err != nil {
		t.Fatal(err)
	}
	return p, s
}
func (x *incrementalServiceFixture) prepareFourth(t *testing.T) (*nexttrust.CandidateCreationPlan, *nexttrust.CandidateCutPlan, *nexttrust.VerifiedCandidateIssuance) {
	t.Helper()
	ctx := t.Context()
	initial := &x.all.Sequence.Initial
	source, _, err := nexttrust.BuildCandidateFixtureReader(x.minimal, nexttrust.CandidateFixtureReaderBudget{MaxRoots: 7, MaxObjects: 64, MaxBytes: 16 << 20})
	if err != nil {
		t.Fatal(err)
	}
	expected := nextwire.VersionID{Artifact: x.f.first.creation.Version.Artifact, Commit: x.all.Sequence.Epochs[2].Commits[0].Owner.Statement}
	req := &nexttrust.CandidateUpdateInput{Expected: expected, Value: nexttrust.CandidateCreationInput{Metadata: nextwire.Metadata{Name: "durable incremental", MediaType: "application/octet-stream", Merge: nextwire.MergeOpaque, Tags: []string{}, Annotations: map[string]string{}}, Data: []byte("cut-4")}}
	update, err := nexttrust.PrepareCandidateIncrementalUpdate(ctx, source, initial, x.prior, x.f.first.device.signer, req, &x.f.b)
	if err != nil {
		t.Fatal(err)
	}
	x.minimal = append(x.minimal, update.Bundle)
	source, _, err = nexttrust.BuildCandidateFixtureReader(x.minimal, nexttrust.CandidateFixtureReaderBudget{MaxRoots: 7, MaxObjects: 64, MaxBytes: 16 << 20})
	if err != nil {
		t.Fatal(err)
	}
	cut, err := nexttrust.PrepareCandidateIncrementalCut(ctx, source, initial, x.prior, &update.Locator, x.f.first.device.signer, &x.f.b)
	if err != nil {
		t.Fatal(err)
	}
	prepared, err := nexttrust.PrepareCandidateIncrementalIssuance(ctx, source, initial, x.prior, &update.Locator, cut, x.f.b.Sequence, 16<<20)
	if err != nil {
		t.Fatal(err)
	}
	pub, err := x.pub.Publish(ctx, []nexttrust.CandidateFixtureBundle{update.Bundle}, []nexttrust.CandidateFixtureLocator{update.Locator}, x.b)
	if err != nil {
		t.Fatal(err)
	}
	x.base = append(x.base, pub.Bindings...)
	return update, cut, prepared
}
func (x *incrementalServiceFixture) faultAfterAnchor(t *testing.T, cut *nexttrust.CandidateCutPlan) {
	t.Helper()
	e, err := nexttrust.EncodeCandidateOCIFixtureRoot(&cut.Bundles[0], &cut.Cut.Anchor, x.b.Roots)
	if err != nil {
		t.Fatal(err)
	}
	x.fault.mu.Lock()
	defer x.fault.mu.Unlock()
	x.fault.method = http.MethodPut
	x.fault.path = "/v2/" + fixtureOCIRepository(&cut.Cut.Anchor) + "/manifests/" + e.Manifest.Digest.String()
	x.fault.after = true
	x.fault.enabled = true
}
func TestCandidateIncrementalDurableServiceRestartAndWarmContinuation(t *testing.T) {
	t.Parallel()
	checkCandidateIncrementalDurableMode(t, false)
}
func TestCandidatePositionalIncrementalDurableServiceRestart(t *testing.T) {
	t.Parallel()
	checkCandidateIncrementalDurableMode(t, true)
}
func checkCandidateIncrementalDurableMode(t *testing.T, positional bool) {
	t.Helper()
	x := newIncrementalServiceFixtureMode(t, positional)
	ctx := t.Context()
	initial := &x.all.Sequence.Initial
	update, cut, prepared := x.prepareFourth(t)
	pin, svc := x.open(t)
	before := x.fault.r.publicationCounts()
	if got, err := svc.BeginIncremental(ctx, prepared, initial, x.older, &update.Locator, x.f.b.Sequence, 4); got != nil || !errors.Is(err, nexttrust.ErrCandidatePinLink) {
		t.Fatal(got, err)
	}
	if after := x.fault.r.publicationCounts(); before != after {
		t.Fatal("wrong predecessor wrote")
	}
	x.faultAfterAnchor(t, cut)
	if got, err := svc.BeginIncremental(ctx, prepared, initial, x.prior, &update.Locator, x.f.b.Sequence, 4); got != nil || err == nil {
		t.Fatal(got, err)
	}
	hits, accepted := x.fault.disable()
	if hits == 0 || accepted == 0 {
		t.Fatal("actual accepted Anchor fault not reached")
	}
	p, err := pin.Read(ctx)
	if err != nil || p.Value.Sequence != 3 || p.LocalGeneration != 4 {
		t.Fatal(p, err)
	}
	pending, err := pin.ReadIssuance(ctx)
	raw, e := prepared.Wire()
	if err != nil || e != nil || !bytes.Equal(raw, pending.Wire()) {
		t.Fatal(err, e)
	}
	// Fresh service, no original prepared plan or signer. Persisted pin
	// cannot substitute for an actual independently reconstructed receipt.
	pin, svc = x.open(t)
	before = x.fault.r.publicationCounts()
	if got, err := svc.ResumeIncremental(ctx, initial, &nexttrust.CandidatePinReceipt{}, &update.Locator, x.f.b.Sequence, 4); got != nil || !errors.Is(err, artifact.ErrInvalid) {
		t.Fatal(got, err)
	}
	reconstructed, err := x.fullReceipt(ctx, 3)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := svc.ResumeIncremental(ctx, initial, reconstructed, &update.Locator, x.f.b.Sequence, 3); got != nil || !errors.Is(err, nexttrust.ErrCandidatePinGeneration) {
		t.Fatal(got, err)
	}
	if after := x.fault.r.publicationCounts(); before != after {
		t.Fatal("invalid/stale resume wrote")
	}
	out, err := svc.ResumeIncremental(ctx, initial, reconstructed, &update.Locator, x.f.b.Sequence, 4)
	if err != nil || out.Pin.LocalGeneration != 5 || out.Pin.Value.Sequence != 4 || out.Pin.Value.Anchor != cut.Cut.Anchor.Owner {
		t.Fatal(out, err)
	}
	v, err := out.Receipt.BoundedValue()
	if err != nil || v != out.Pin.Value {
		t.Fatal(v, err)
	}
	if _, err := pin.ReadIssuance(ctx); !errors.Is(err, nextpinlocal.ErrNoCandidateIssuance) {
		t.Fatal(err)
	}
	before = x.fault.r.publicationCounts()
	retry, err := svc.BeginIncremental(ctx, prepared, initial, reconstructed, &update.Locator, x.f.b.Sequence, 5)
	if err != nil || retry.Pin.Value != v || retry.Pin.LocalGeneration != 5 {
		t.Fatal(retry, err)
	}
	if after := x.fault.r.publicationCounts(); before != after {
		t.Fatal("completed incremental retry wrote")
	}
	checkWarmIncrementalContinuation(t, x, out.Receipt, update, cut)
}
func checkWarmIncrementalContinuation(t *testing.T, x *incrementalServiceFixture, prior *nexttrust.CandidatePinReceipt, prevUpdate *nexttrust.CandidateCreationPlan, prevCut *nexttrust.CandidateCutPlan) {
	t.Helper()
	ctx := t.Context()
	initial := &x.all.Sequence.Initial
	bind := boundedBindings(t, x.full, initial.Root, initial.Grant, initial.Anchor)
	locs := []nexttrust.CandidateFixtureLocator{prevCut.Cut.Anchor, prevCut.Cut.Snapshot, prevCut.Cut.Coverage}
	for i := range prevCut.Bundles {
		e, err := nexttrust.EncodeCandidateOCIFixtureRoot(&prevCut.Bundles[i], &locs[i], x.b.Roots)
		if err != nil {
			t.Fatal(err)
		}
		bind = append(bind, e.Binding)
	}
	reader, err := nextfixtureoci.NewLocalReader(x.host, testControlRepo, testDataRepo, bind, x.b.Roots)
	if err != nil {
		t.Fatal(err)
	}
	got, err := nexttrust.ReadCandidatePinnedCurrent(ctx, reader, initial, prior, x.f.b.Sequence)
	if err != nil || got.Digest != nextwire.Digest(sha256.Sum256([]byte("cut-4"))) {
		t.Fatal(got, err)
	}
	// Returned actual live receipt can authorize next current edit with
	// minimal exact context; no full audit or previous Commit available.
	minimal := append([]nexttrust.CandidateFixtureBundle{}, x.minimal[:3]...)
	minimal = append(minimal, prevCut.Bundles...)
	source, _, err := nexttrust.BuildCandidateFixtureReader(minimal, nexttrust.CandidateFixtureReaderBudget{MaxRoots: 6, MaxObjects: 64, MaxBytes: 16 << 20})
	if err != nil {
		t.Fatal(err)
	}
	req := &nexttrust.CandidateUpdateInput{Expected: prevUpdate.Version, Value: nexttrust.CandidateCreationInput{Metadata: nextwire.Metadata{Name: "next warm", MediaType: "application/octet-stream", Merge: nextwire.MergeOpaque, Tags: []string{}, Annotations: map[string]string{}}, Data: []byte("cut-5")}}
	next, err := nexttrust.PrepareCandidateIncrementalUpdate(ctx, source, initial, prior, x.f.first.device.signer, req, &x.f.b)
	if err != nil || next.Version.Artifact != prevUpdate.Version.Artifact {
		t.Fatal(next, err)
	}
}

func checkPositionalRetainedSequence(t *testing.T, host string, bindings []nexttrust.CandidateOCIRootBinding, b *nextfixtureoci.LocalFixturePublicationBudget, in *nexttrust.CandidateFixtureSequenceInput, fb nexttrust.CandidateFixtureBudget) {
	t.Helper()
	reader, err := nextfixtureoci.NewLocalReader(host, testControlRepo, testDataRepo, bindings, b.Roots)
	if err != nil {
		t.Fatal(err)
	}
	got, err := nexttrust.RunCandidateFixtureSequence(t.Context(), reader, in, &nexttrust.CandidateFixtureSequenceBudget{Fixture: fb, MaxCuts: 3, MaxRetainedAnchors: 4, MaxRetainedReceipts: 3})
	if err != nil || got == nil || len(got.Cuts) != 3 || got.Cuts[2].Anchor != in.Epochs[2].Cut.Anchor.Owner || got.PeakRetainedAnchors != 4 || got.PeakRetainedReceipts != 3 {
		t.Fatal(got, err)
	}
}
