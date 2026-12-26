package nexttrust_test

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"testing"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/nextfixtureoci"
	"github.com/enbu-net/enbu/pkg/artifact/nexttrust"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
	"github.com/opencontainers/go-digest"
)

func boundedBindings(t *testing.T, all []nexttrust.CandidateOCIRootBinding, locs ...nexttrust.CandidateFixtureLocator) []nexttrust.CandidateOCIRootBinding {
	t.Helper()
	out := make([]nexttrust.CandidateOCIRootBinding, 0, len(locs))
	for _, loc := range locs {
		found := false
		for i := range all {
			if all[i].Locator == loc {
				out = append(out, all[i])
				found = true
				break
			}
		}
		if !found {
			t.Fatal("missing exact requested binding")
		}
	}
	return out
}
func measureIncrementalBounded(t *testing.T, f *boundedTestContext, in *nexttrust.CandidateFixtureSequenceInput, host string, all []nexttrust.CandidateOCIRootBinding, roots nexttrust.CandidateOCIBudget, m *boundedMeterRegistry) {
	t.Helper()
	ctx := t.Context()
	n := len(in.Epochs)
	past := *in
	past.Epochs = past.Epochs[:n-1]
	full, err := nextfixtureoci.NewLocalReader(host, testControlRepo, testDataRepo, all[:5+4*(n-1)], roots)
	if err != nil {
		t.Fatal(err)
	}
	m0, b0, _ := m.r.counts()
	bytes0 := m.getBytes()
	prior, err := nexttrust.VerifyCandidateBoundedPin(ctx, full, &past, f.b.Sequence)
	if err != nil {
		t.Fatal(err)
	}
	pv, err := prior.Value()
	if err != nil || pv.Sequence != uint64(n-1) {
		t.Fatal(pv, err)
	}
	m1, b1, _ := m.r.counts()
	if m1-m0 > 5+4*(n-1) || b1-b0 > 21+8*(n-1) {
		t.Fatal("full restart proof grew beyond observed bound", m1-m0, b1-b0)
	}
	t.Logf("restart full live receipt reconstruction %d Cuts: GET manifest=%d blob=%d bytes=%d", n-1, m1-m0, b1-b0, m.getBytes()-bytes0)
	prevCut := past.Epochs[n-2].Cut
	next := in.Epochs[n-1]
	i := &in.Initial
	// There is deliberately no old Commit, old Anchor after genesis,
	// old Snapshot, or old Coverage binding available here.
	priorLocs := []nexttrust.CandidateFixtureLocator{i.Root, i.Grant, i.Anchor, prevCut.Anchor, prevCut.Snapshot, prevCut.Coverage}
	pinned, err := nextfixtureoci.NewLocalReader(host, testControlRepo, testDataRepo, boundedBindings(t, all, priorLocs...), roots)
	if err != nil {
		t.Fatal(err)
	}
	m0, b0, _ = m.r.counts()
	bytes0 = m.getBytes()
	read, err := nexttrust.ReadCandidatePinnedCurrent(ctx, pinned, i, prior, f.b.Sequence)
	if err != nil || read.Version.Commit != past.Epochs[n-2].Commits[0].Owner.Statement {
		t.Fatal(read, err)
	}
	expected := nextwire.Digest(sha256.Sum256([]byte(fmt.Sprintf("cut-%d", n-1))))
	if read.Digest != expected {
		t.Fatal(read)
	}
	m1, b1, _ = m.r.counts()
	if m1-m0 > 5 || b1-b0 > 21 {
		t.Fatal("ordinary pinned read grew", m1-m0, b1-b0)
	}
	t.Logf("ordinary pinned exact data read seq%d: GET manifest=%d blob=%d bytes=%d", n-1, m1-m0, b1-b0, m.getBytes()-bytes0)
	allLocs := append([]nexttrust.CandidateFixtureLocator(nil), priorLocs...)
	allLocs = append(allLocs, next.Commits[0], next.Cut.Anchor, next.Cut.Snapshot, next.Cut.Coverage)
	inc, err := nextfixtureoci.NewLocalReader(host, testControlRepo, testDataRepo, boundedBindings(t, all, allLocs...), roots)
	if err != nil {
		t.Fatal(err)
	}
	m0, b0, _ = m.r.counts()
	bytes0 = m.getBytes()
	receipt, err := nexttrust.VerifyCandidateIncrementalPin(ctx, inc, i, prior, &next.Commits[0], &next.Cut, f.b.Sequence)
	if err != nil {
		t.Fatal(err)
	}
	v, err := receipt.Value()
	if err != nil || v.Sequence != uint64(n) || v.Anchor != next.Cut.Anchor.Owner {
		t.Fatal(v, err)
	}
	m1, b1, _ = m.r.counts()
	if m1-m0 > 9 || b1-b0 > 28+n {
		t.Fatal("incremental ownership read exceeded bound", n, m1-m0, b1-b0)
	}
	t.Logf("incremental successor pin %d→%d (full current page ownership): GET manifest=%d blob=%d bytes=%d", n-1, n, m1-m0, b1-b0, m.getBytes()-bytes0)
	if got, err := nexttrust.ReadCandidatePinnedCurrent(ctx, pinned, i, &nexttrust.CandidatePinReceipt{}, f.b.Sequence); got != nil || !errors.Is(err, artifact.ErrInvalid) {
		t.Fatal(got, err)
	}
}

func TestCandidateIncrementalAuthorWithExactPriorBindings(t *testing.T) {
	t.Parallel()
	f := newBoundedTestContext(t, 4)
	ctx := t.Context()
	_, locs, err := nexttrust.BuildCandidateFixtureReader(f.bundles, nexttrust.CandidateFixtureReaderBudget{MaxRoots: 9, MaxObjects: 128, MaxBytes: 16 << 20})
	if err != nil {
		t.Fatal(err)
	}
	r := newPublishingRegistry()
	pub, host := useFixturePublisher(t, r)
	b := publicationBudget(13, nextfixtureoci.ReuseUploadedBlobInOperation)
	published, err := pub.Publish(ctx, f.bundles, locs, b)
	if err != nil {
		t.Fatal(err)
	}
	reader, err := nextfixtureoci.NewLocalReader(host, testControlRepo, testDataRepo, published.Bindings, b.Roots)
	if err != nil {
		t.Fatal(err)
	}
	prior, err := nexttrust.VerifyCandidateBoundedPin(ctx, reader, &f.input, f.b.Sequence)
	if err != nil {
		t.Fatal(err)
	}
	initial := &f.input.Initial
	first := f.input.Epochs[0].Cut
	// Current data read is independent of historical page availability.
	// Simulate losing the actual prior history ciphertext while the
	// exact signed Snapshot manifest remains. Restore before authoring.
	historyPage := f.bundles[7].Objects[2]
	path := "/v2/" + testDataRepo + "/blobs/" + digest.FromBytes(historyPage).String()
	r.mu.Lock()
	saved, ok := r.responses[path]
	delete(r.responses, path)
	r.mu.Unlock()
	if !ok {
		t.Fatal("missing fixture history page")
	}
	if got, err := nexttrust.ReadCandidatePinnedCurrent(ctx, reader, initial, prior, f.b.Sequence); err != nil || got.Digest != nextwire.Digest(sha256.Sum256(f.first.data)) {
		t.Fatal(got, err)
	}
	r.mu.Lock()
	r.responses[path] = saved
	r.mu.Unlock()
	// Actual prior opaque receipt + six exact prior context roots only.
	bind := boundedBindings(t, published.Bindings, initial.Root, initial.Grant, initial.Anchor, first.Anchor, first.Snapshot, first.Coverage)
	minimal := make([]nexttrust.CandidateFixtureBundle, 0, 7)
	for i := range bind {
		for j := range locs {
			if bind[i].Locator == locs[j] {
				minimal = append(minimal, f.bundles[j])
				break
			}
		}
	}
	source, _, err := nexttrust.BuildCandidateFixtureReader(minimal, nexttrust.CandidateFixtureReaderBudget{MaxRoots: 7, MaxObjects: 64, MaxBytes: 16 << 20})
	if err != nil {
		t.Fatal(err)
	}
	req := &nexttrust.CandidateUpdateInput{Expected: f.first.creation.Version, Value: nexttrust.CandidateCreationInput{Metadata: nextwire.Metadata{Name: "incremental actual", MediaType: "application/octet-stream", Merge: nextwire.MergeOpaque, Tags: []string{}, Annotations: map[string]string{}}, Data: []byte("cut-2")}}
	got, err := nexttrust.PrepareCandidateIncrementalUpdate(ctx, source, initial, prior, f.first.device.signer, req, &f.b)
	if err != nil {
		t.Fatal(err)
	}
	if got.Version.Artifact != req.Expected.Artifact || got.Version == req.Expected {
		t.Fatal(got.Version)
	}
	// Full proof would fail when the original Commit root isn't present.
	if _, err := nexttrust.PrepareCandidateBoundedUpdate(ctx, source, &f.input, f.first.device.signer, req, &f.b); err == nil {
		t.Fatal("ordinary full author unexpectedly found omitted first Commit")
	}
	minimal = append(minimal, got.Bundle)
	source, _, err = nexttrust.BuildCandidateFixtureReader(minimal, nexttrust.CandidateFixtureReaderBudget{MaxRoots: 7, MaxObjects: 64, MaxBytes: 16 << 20})
	if err != nil {
		t.Fatal(err)
	}
	cut, err := nexttrust.PrepareCandidateIncrementalCut(ctx, source, initial, prior, &got.Locator, f.first.device.signer, &f.b)
	if err != nil {
		t.Fatal(err)
	}
	ordered := []nexttrust.CandidateFixtureBundle{got.Bundle, cut.Bundles[1], cut.Bundles[2], cut.Bundles[0]}
	ll := []nexttrust.CandidateFixtureLocator{got.Locator, cut.Cut.Snapshot, cut.Cut.Coverage, cut.Cut.Anchor}
	newRoots, err := pub.Publish(ctx, ordered, ll, b)
	if err != nil {
		t.Fatal(err)
	}
	bind = append(bind, newRoots.Bindings...)
	inc, err := nextfixtureoci.NewLocalReader(host, testControlRepo, testDataRepo, bind, b.Roots)
	if err != nil {
		t.Fatal(err)
	}
	next, err := nexttrust.VerifyCandidateIncrementalPin(ctx, inc, initial, prior, &got.Locator, &cut.Cut, f.b.Sequence)
	if err != nil {
		t.Fatal(err)
	}
	v, err := next.Value()
	if err != nil || v.Sequence != 2 || v.Anchor != cut.Cut.Anchor.Owner {
		t.Fatal(v, err)
	}
	// Independent full retained verification agrees with the incremental
	// successor, using all actual roots but no prior receipt.
	f.input.Epochs = append(f.input.Epochs, nexttrust.CandidateFixtureEpoch{Commits: []nexttrust.CandidateFixtureLocator{got.Locator}, Cut: cut.Cut})
	reader, err = nextfixtureoci.NewLocalReader(host, testControlRepo, testDataRepo, append(published.Bindings, newRoots.Bindings...), b.Roots)
	if err != nil {
		t.Fatal(err)
	}
	full, err := nexttrust.VerifyCandidateBoundedPin(ctx, reader, &f.input, f.b.Sequence)
	if err != nil {
		t.Fatal(err)
	}
	fv, err := full.Value()
	if err != nil || fv != v {
		t.Fatal(fv, v, err)
	}
	// A new root lacking an old referenced ciphertext cannot produce
	// a full successor receipt even with a valid signed history index.
	damaged := append([]nexttrust.CandidateFixtureBundle{}, cut.Bundles...)
	objects := append([][]byte{}, damaged[1].Objects...)
	objects = append(objects[:2], objects[3:]...)
	damaged[1].Objects = objects
	_, dl, err := nexttrust.BuildCandidateFixtureReader(damaged, nexttrust.CandidateFixtureReaderBudget{MaxRoots: 3, MaxObjects: 32, MaxBytes: 16 << 20})
	if err != nil {
		t.Fatal(err)
	}
	bad, err := pub.Publish(ctx, []nexttrust.CandidateFixtureBundle{damaged[1]}, []nexttrust.CandidateFixtureLocator{dl[1]}, b)
	if err != nil {
		t.Fatal(err)
	}
	badCut := cut.Cut
	badCut.Snapshot = dl[1]
	newBind := boundedBindings(t, bind, initial.Root, initial.Grant, initial.Anchor, first.Anchor, first.Snapshot, first.Coverage, got.Locator, cut.Cut.Anchor, cut.Cut.Coverage)
	newBind = append(newBind, bad.Bindings...)
	badReader, err := nextfixtureoci.NewLocalReader(host, testControlRepo, testDataRepo, newBind, b.Roots)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := nexttrust.VerifyCandidateIncrementalPin(ctx, badReader, initial, prior, &got.Locator, &badCut, f.b.Sequence); got != nil || !errors.Is(err, nexttrust.ErrFixtureObjectMissing) {
		t.Fatal(got, err)
	}
}
