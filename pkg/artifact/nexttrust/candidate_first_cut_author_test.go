package nexttrust_test

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"testing"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/nextfixtureoci"
	"github.com/enbu-net/enbu/pkg/artifact/nextrepo"
	"github.com/enbu-net/enbu/pkg/artifact/nexttrust"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
	"github.com/enbu-net/enbu/pkg/signing"
)

type actualCutAuthorFixture struct {
	device   testDevice
	input    nexttrust.CandidateFirstCutInput
	budget   nexttrust.CandidateFirstCutBudget
	bundles  []nexttrust.CandidateFixtureBundle
	source   *nexttrust.CandidateFixtureReader
	creation *nexttrust.CandidateCreationPlan
	data     []byte
}

func buildActualCutAuthor(t *testing.T, blob bool) actualCutAuthorFixture {
	t.Helper()
	return buildActualCutAuthorMode(t, blob, false)
}
func buildActualCutAuthorMode(t *testing.T, blob, positional bool) actualCutAuthorFixture {
	t.Helper()
	seed := make([]byte, signing.SoftwareSeedSize)
	if _, err := rand.Read(seed); err != nil {
		t.Fatal(err)
	}
	device, pair := fixtureDeviceBytes(t, seed)
	clear(seed)
	gen, err := nextrepo.PrepareCandidateGenesis(t.Context(), device.signer, pair.PublicKey, "owner", nextrepo.CandidateGenesisBudget{RecordBytes: limit, PackBytes: limit, TotalBytes: 8 << 20, Payload: replayPayloadBudget, PositionalPath: positional})
	if err != nil {
		t.Fatal(err)
	}
	source, _, err := nexttrust.BuildCandidateFixtureReader(gen.Bundles, nexttrust.CandidateFixtureReaderBudget{MaxRoots: 5, MaxObjects: 32, MaxBytes: 8 << 20})
	if err != nil {
		t.Fatal(err)
	}
	in := nexttrust.CandidateFixtureInput{Genesis: gen.Genesis, Root: gen.Root, Grant: gen.Grant, Anchor: gen.Anchor, Snapshot: gen.Snapshot, Device: gen.Device, Identity: pair.Identity, PathMode: gen.PathMode}
	data := []byte("actual cut inline content")
	if blob {
		data = make([]byte, int(nextwire.MaterialChunkBytes)+17)
		for i := range data {
			data[i] = byte(i % 251)
		}
	}
	b := candidateBudget
	b.MaxPackBytes = materialPackLimit
	b.Material = nexttrust.CandidateFixtureMaterialBudget{MaxRequests: 2, MaxChunks: 4, MaxFetchedBytes: 32 << 20, MaxPackBytes: materialPackLimit}
	req := &nexttrust.CandidateCreationInput{Metadata: nextwire.Metadata{Name: "actual authored cut", MediaType: "application/octet-stream", Merge: nextwire.MergeOpaque, Tags: []string{}, Annotations: map[string]string{}}, Data: data, Blob: blob}
	created, err := nextrepo.PrepareCandidateCreation(t.Context(), source, &in, device.signer, req, nexttrust.CandidateCreationBudget{Fixture: b, MaxMaterialBytes: 8 << 20, MaxChunks: 2, MaxPlanBytes: 16 << 20})
	if err != nil || created == nil {
		t.Fatal(err)
	}
	bundles := append(append([]nexttrust.CandidateFixtureBundle{}, gen.Bundles...), created.Bundle)
	source, _, err = nexttrust.BuildCandidateFixtureReader(bundles, nexttrust.CandidateFixtureReaderBudget{MaxRoots: 6, MaxObjects: 64, MaxBytes: 32 << 20})
	if err != nil {
		t.Fatal(err)
	}
	return actualCutAuthorFixture{device: device, input: nexttrust.CandidateFirstCutInput{Initial: in, InitialCoverage: gen.Coverage, Commit: created.Locator}, budget: nexttrust.CandidateFirstCutBudget{Fixture: b, MaxMaterialBytes: 8 << 20, MaxChunks: 2, MaxPlanBytes: 16 << 20}, bundles: bundles, source: source, creation: created, data: data}
}
func TestCandidateActualFirstCutAuthorInlineAndBlob(t *testing.T) {
	t.Parallel()
	for _, blob := range []bool{false, true} {
		f := buildActualCutAuthor(t, blob)
		plan, err := nextrepo.PrepareCandidateFirstCut(t.Context(), f.source, &f.input, f.device.signer, f.budget)
		if err != nil || plan == nil {
			t.Fatal(err)
		}
		if len(plan.Bundles) != 3 || len(plan.Bundles[0].Objects) != 1 || len(plan.Bundles[2].Objects) != 1 {
			t.Fatal("wrong owned roots")
		}
		want := 3
		if blob {
			want += 2
		}
		if len(plan.Bundles[1].Objects) != want {
			t.Fatal("wrong snapshot owned object count")
		}
		for i, raw := range f.creation.Bundle.Objects[2:] {
			if !bytes.Equal(raw, plan.Bundles[1].Objects[3+i]) {
				t.Fatal("unchanged material reencrypted")
			}
		}
		checkActualAuthoredCut(t, &f, plan)
	}
}
func checkActualAuthoredCut(t *testing.T, f *actualCutAuthorFixture, plan *nexttrust.CandidateFirstCutPlan) {
	t.Helper()
	bundles := append(append([]nexttrust.CandidateFixtureBundle{}, f.bundles...), plan.Bundles...)
	store, locs, err := nexttrust.BuildCandidateFixtureReader(bundles, nexttrust.CandidateFixtureReaderBudget{MaxRoots: 9, MaxObjects: 128, MaxBytes: 64 << 20})
	if err != nil {
		t.Fatal(err)
	}
	if locs[6] != plan.Cut.Anchor || locs[7] != plan.Cut.Snapshot || locs[8] != plan.Cut.Coverage {
		t.Fatal("cut locator changed")
	}
	got, err := nexttrust.CheckCandidateFirstCut(t.Context(), store, &f.input, &plan.Cut, f.budget.Fixture)
	checkCandidateAuthoredObservation(t, got, err, plan, f.creation.Version, f.data)
	// Original source never acquired an authored Anchor through prepare.
	if got, err := nexttrust.CheckCandidateFirstCut(t.Context(), f.source, &f.input, &plan.Cut, f.budget.Fixture); got != nil || !errors.Is(err, nexttrust.ErrFixtureObjectMissing) {
		t.Fatal(got, err)
	}
	// Real local-only publication and independent readback of all roots.
	r := newPublishingRegistry()
	pub, host := useFixturePublisher(t, r)
	pb := publicationBudget(9, nextfixtureoci.ReuseUploadedBlobInOperation)
	v, err := pub.Publish(t.Context(), bundles, locs, pb)
	if err != nil || v == nil {
		t.Fatal(err)
	}
	reader, err := nextfixtureoci.NewLocalReader(host, testControlRepo, testDataRepo, v.Bindings, pb.Roots)
	if err != nil {
		t.Fatal(err)
	}
	got, err = nexttrust.CheckCandidateFirstCut(t.Context(), reader, &f.input, &plan.Cut, f.budget.Fixture)
	checkCandidateAuthoredObservation(t, got, err, plan, f.creation.Version, f.data)
	m, n, other := r.counts()
	if other != 0 {
		t.Fatal(other)
	}
	c := r.publicationCounts()
	t.Logf("actual authored first cut, %d bytes: HEAD=%d POST=%d blobPUT=%d manifestPUT=%d; fresh verification GET manifest=%d blob=%d", len(f.data), c.heads, c.posts, c.blobPuts, c.manifestPuts, m, n)
}
func checkCandidateAuthoredObservation(t *testing.T, got *nexttrust.CandidateFirstCutObservation, err error, plan *nexttrust.CandidateFirstCutPlan, version nextwire.VersionID, data []byte) {
	t.Helper()

	if err != nil || got == nil || got.Anchor != plan.Cut.Anchor.Owner || got.Version != version || got.CoverageCount != 1 || got.HistoryGroups != 1 || got.Material.VerifiedBytes != uint64(len(data)) || got.Material.Digest != nextwire.Digest(sha256.Sum256(data)) {
		t.Fatal(got, err)
	}
}
func TestCandidateFirstCutRejectsWrongAuthorityAndBudget(t *testing.T) {
	t.Parallel()
	f := buildActualCutAuthor(t, true)
	other, _ := fixtureDeviceSeed(t, 9)
	if got, err := nextrepo.PrepareCandidateFirstCut(t.Context(), f.source, &f.input, other.signer, f.budget); got != nil || !errors.Is(err, artifact.ErrAuthority) {
		t.Fatal(got, err)
	}
	b := f.budget
	b.MaxChunks = 1
	if got, err := nextrepo.PrepareCandidateFirstCut(t.Context(), f.source, &f.input, f.device.signer, b); got != nil || !errors.Is(err, nextwire.ErrPayloadBudget) {
		t.Fatal(got, err)
	}
}

func TestCandidatePositionalActualFirstCut(t *testing.T) {
	t.Parallel()
	for _, blob := range []bool{false, true} {
		f := buildActualCutAuthorMode(t, blob, true)
		if f.input.Initial.PathMode != nexttrust.CandidateFixturePositionalIndexedPath {
			t.Fatal("wrong explicit mode")
		}
		plan, err := nextrepo.PrepareCandidateFirstCut(t.Context(), f.source, &f.input, f.device.signer, f.budget)
		if err != nil || plan == nil {
			t.Fatal(err)
		}
		if len(plan.Bundles[0].Objects) != 1 {
			t.Fatal("ordinary Cut must not introduce any path pack")
		}
		checkActualAuthoredCut(t, &f, plan)
		bundles := append(append([]nexttrust.CandidateFixtureBundle{}, f.bundles...), plan.Bundles...)
		reader, _, err := nexttrust.BuildCandidateFixtureReader(bundles, nexttrust.CandidateFixtureReaderBudget{MaxRoots: 9, MaxObjects: 128, MaxBytes: 64 << 20})
		if err != nil {
			t.Fatal(err)
		}
		in := f.input.Initial
		in.Commits = []nexttrust.CandidateFixtureLocator{f.creation.Locator}
		in.Cut = &plan.Cut
		got, err := nexttrust.RunCandidateFixtureReplay(t.Context(), reader, &in, f.budget.Fixture)
		if err != nil || got == nil || got.CheckedSuccessor == nil || *got.CheckedSuccessor != plan.Cut.Anchor.Owner || got.IndexedPathLoads != 1 || got.IndexedPathPageLoads != 1 {
			t.Fatal(got, err)
		}
		in.PathMode = nexttrust.CandidateFixtureDirectPath
		if got, err := nexttrust.RunCandidateFixtureReplay(t.Context(), reader, &in, f.budget.Fixture); got != nil || err == nil {
			t.Fatal("wrong mode accepted", err)
		}
	}
}

func TestCandidatePositionalCutRejectsSignedChangedPaths(t *testing.T) {
	t.Parallel()
	f := buildActualCutAuthorMode(t, false, true)
	plan, err := nextrepo.PrepareCandidateFirstCut(t.Context(), f.source, &f.input, f.device.signer, f.budget)
	if err != nil {
		t.Fatal(err)
	}
	envelope, err := nextwire.DecodeTrustEnvelope(nextwire.AnchorStatement, plan.Bundles[0].Objects[0], limit)
	if err != nil {
		t.Fatal(err)
	}
	body, _, err := nextwire.DecodeAnchorBody(envelope.Body, limit)
	if err != nil {
		t.Fatal(err)
	}
	body.Keys.Paths[0] ^= 1
	raw, _, err := nextwire.EncodeAnchorBody(body, limit)
	if err != nil {
		t.Fatal(err)
	}
	wire, ref := signed(t, nextwire.AnchorStatement, raw, f.device)
	added := append([]nexttrust.CandidateFixtureBundle{}, plan.Bundles...)
	for i := range added {
		added[i].Owner = ref
	}
	added[0].Objects = [][]byte{wire}
	store, cut := buildFirstCutTestStore(t, f.bundles, added)
	if got, err := nexttrust.CheckCandidateFirstCut(t.Context(), store, &f.input, cut, f.budget.Fixture); got != nil || !errors.Is(err, nexttrust.ErrHandoverUnsupported) {
		t.Fatal("changed Paths accepted", got, err)
	}
}
