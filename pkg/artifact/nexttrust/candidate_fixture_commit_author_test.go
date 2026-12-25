package nexttrust_test

import (
	"bytes"
	"crypto/rand"
	"crypto/sha512"
	"errors"
	"testing"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/nextfixtureoci"
	"github.com/enbu-net/enbu/pkg/artifact/nextrepo"
	"github.com/enbu-net/enbu/pkg/artifact/nexttrust"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
	"github.com/enbu-net/enbu/pkg/signing"
)

func TestCandidateCreationReadOnlyMatchingSignerDenied(t *testing.T) {
	t.Parallel()
	f := buildCandidateFixture(t, candidateOptions{readOnly: true})
	// The existing synthetic fixture uses this fixed test signer;
	// independently check that it matches the actual signed device Card.
	seed := bytes.Repeat([]byte{1}, signing.SoftwareSeedSize)
	s, err := signing.NewSoftwareSigner(seed)
	clear(seed)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	card, id, err := nextwire.DecodeDeviceCard(f.bundles[1].Objects[1], limit)
	if err != nil || id != f.in.Device || !s.Public().Equal(card.Key) {
		t.Fatal(err)
	}
	initial := f.in
	initial.Commits = nil
	initial.Cut = nil
	initial.MaterialReads = nil
	req := &nexttrust.CandidateCreationInput{Metadata: nextwire.Metadata{Name: "read only", MediaType: "application/octet-stream", Merge: nextwire.MergeOpaque, Tags: []string{}, Annotations: map[string]string{}}, Data: []byte("synthetic")}
	b := nexttrust.CandidateCreationBudget{Fixture: candidateBudget, MaxMaterialBytes: 1024, MaxChunks: 1, MaxPlanBytes: limit}
	if _, err := nexttrust.RunCandidateFixtureReplay(t.Context(), f.reader, &initial, candidateBudget); err != nil {
		t.Fatal("read-only identity should be a valid actual reader", err)
	}
	if plan, err := nextrepo.PrepareCandidateCreation(t.Context(), f.reader, &initial, s, req, b); plan != nil || !errors.Is(err, artifact.ErrAuthority) {
		t.Fatal(plan, err)
	}
}

func TestCandidateCreationLocalPublicationAndFreshReadback(t *testing.T) {
	t.Parallel()
	seed := make([]byte, signing.SoftwareSeedSize)
	if _, err := rand.Read(seed); err != nil {
		t.Fatal(err)
	}
	device, pair := fixtureDeviceBytes(t, seed)
	clear(seed)
	gen, err := nextrepo.PrepareCandidateGenesis(t.Context(), device.signer, pair.PublicKey, "owner", nextrepo.CandidateGenesisBudget{RecordBytes: limit, PackBytes: limit, TotalBytes: 8 << 20, Payload: replayPayloadBudget})
	if err != nil {
		t.Fatal(err)
	}
	source, _, err := nexttrust.BuildCandidateFixtureReader(gen.Bundles, nexttrust.CandidateFixtureReaderBudget{MaxRoots: 5, MaxObjects: 32, MaxBytes: 8 << 20})
	if err != nil {
		t.Fatal(err)
	}
	initial := nexttrust.CandidateFixtureInput{Genesis: gen.Genesis, Root: gen.Root, Grant: gen.Grant, Anchor: gen.Anchor, Snapshot: gen.Snapshot, Device: gen.Device, Identity: pair.Identity}
	data := make([]byte, int(nextwire.MaterialChunkBytes)+17)
	for i := range data {
		data[i] = byte(i % 251)
	}
	b := candidateBudget
	b.MaxPackBytes = materialPackLimit
	b.Material = nexttrust.CandidateFixtureMaterialBudget{MaxRequests: 1, MaxChunks: 2, MaxFetchedBytes: uint64(len(data)), MaxPackBytes: materialPackLimit}
	request := &nexttrust.CandidateCreationInput{Metadata: nextwire.Metadata{Name: "actual local binary", MediaType: "application/octet-stream", Merge: nextwire.MergeOpaque, Tags: []string{}, Annotations: map[string]string{}}, Data: data, Blob: true}
	plan, err := nextrepo.PrepareCandidateCreation(t.Context(), source, &initial, device.signer, request, nexttrust.CandidateCreationBudget{Fixture: b, MaxMaterialBytes: 8 << 20, MaxChunks: 2, MaxPlanBytes: 16 << 20})
	if err != nil || plan == nil {
		t.Fatal(err)
	}
	bundles := append(append([]nexttrust.CandidateFixtureBundle{}, gen.Bundles...), plan.Bundle)
	_, locs, err := nexttrust.BuildCandidateFixtureReader(bundles, nexttrust.CandidateFixtureReaderBudget{MaxRoots: 6, MaxObjects: 64, MaxBytes: 32 << 20})
	if err != nil {
		t.Fatal(err)
	}
	if locs[5] != plan.Locator {
		t.Fatal("creation locator changed")
	}
	r := newPublishingRegistry()
	pub, host := useFixturePublisher(t, r)
	pb := publicationBudget(6, nextfixtureoci.ReuseUploadedBlobInOperation)
	receipt, err := pub.Publish(t.Context(), bundles, locs, pb)
	if err != nil || receipt == nil {
		t.Fatal(err)
	}
	reader, err := nextfixtureoci.NewLocalReader(host, testControlRepo, testDataRepo, receipt.Bindings, pb.Roots)
	if err != nil {
		t.Fatal(err)
	}
	if obs, err := nexttrust.CheckCandidateGenesis(t.Context(), reader, &initial, &gen.Coverage, b); err != nil || obs == nil {
		t.Fatal(obs, err)
	}
	initial.Commits = []nexttrust.CandidateFixtureLocator{plan.Locator}
	initial.MaterialReads = []nexttrust.CandidateFixtureMaterialRequest{{Version: plan.Version, Mode: nexttrust.CandidateMaterialFull, Source: nexttrust.CandidateMaterialReplayRoot}}
	out, err := nexttrust.RunCandidateFixtureReplay(t.Context(), reader, &initial, b)
	if err != nil || out == nil || len(out.Live) != 1 || out.Live[0] != plan.Version || len(out.MaterialReads) != 1 || out.MaterialReads[0].VerifiedBytes != uint64(len(data)) || out.MaterialReads[0].Digest != artifact.Digest(sha512.Sum384(data)) || out.MaterialReads[0].FetchedChunks != 2 {
		t.Fatal(out, err)
	}
	m, n, other := r.counts()
	if other != 0 {
		t.Fatal(other)
	}
	c := r.publicationCounts()
	t.Logf("fresh actual authored genesis + 4194321-byte binary: HEAD=%d POST=%d blobPUT=%d manifestPUT=%d; fresh verification GET manifest=%d blob=%d", c.heads, c.posts, c.blobPuts, c.manifestPuts, m, n)
}
