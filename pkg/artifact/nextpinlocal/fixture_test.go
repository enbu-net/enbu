package nextpinlocal

import (
	"bytes"
	"context"
	"crypto/rand"
	"testing"

	"github.com/enbu-net/enbu/pkg/age"
	"github.com/enbu-net/enbu/pkg/artifact/nextrepo"
	"github.com/enbu-net/enbu/pkg/artifact/nexttrust"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
	"github.com/enbu-net/enbu/pkg/signing"
	"github.com/opencontainers/go-digest"
	ocispec "github.com/opencontainers/image-spec/specs-go/v1"
)

const testLimit = 1 << 20

type manifestKey struct {
	placement nexttrust.CandidateFixturePlacement
	id        nexttrust.CandidateOCIManifestID
}
type blobKey struct {
	placement nexttrust.CandidateFixturePlacement
	id        digest.Digest
}
type pinMemoryTransport struct {
	manifests map[manifestKey]*nexttrust.CandidateOCIFixtureEncodedRoot
	blobs     map[blobKey][]byte
}

func (s *pinMemoryTransport) ReadManifest(ctx context.Context, place nexttrust.CandidateFixturePlacement, id nexttrust.CandidateOCIManifestID, limit int) (ocispec.Descriptor, []byte, error) {
	if err := ctx.Err(); err != nil {
		return ocispec.Descriptor{}, nil, err
	}
	v := s.manifests[manifestKey{place, id}]
	if v == nil {
		return ocispec.Descriptor{}, nil, nexttrust.ErrFixtureObjectMissing
	}
	if len(v.ManifestBytes) > limit {
		return ocispec.Descriptor{}, nil, nextwire.ErrPayloadBudget
	}
	return v.Manifest, bytes.Clone(v.ManifestBytes), nil
}
func (s *pinMemoryTransport) ReadBlob(ctx context.Context, place nexttrust.CandidateFixturePlacement, d *ocispec.Descriptor, limit int) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	raw, ok := s.blobs[blobKey{place, d.Digest}]
	if !ok {
		return nil, nexttrust.ErrFixtureObjectMissing
	}
	if len(raw) > limit {
		return nil, nextwire.ErrPayloadBudget
	}
	return bytes.Clone(raw), nil
}
func pinTestOCI(t *testing.T, bundles []nexttrust.CandidateFixtureBundle) *nexttrust.CandidateFixtureOCIReader {
	t.Helper()
	_, locs, err := nexttrust.BuildCandidateFixtureReader(bundles, nexttrust.CandidateFixtureReaderBudget{MaxRoots: len(bundles), MaxObjects: 128, MaxBytes: 16 << 20})
	if err != nil {
		t.Fatal(err)
	}
	b := nexttrust.CandidateOCIBudget{MaxRoots: len(bundles), MaxManifestBytes: testLimit, MaxObjectsPerRoot: 128}
	tr := &pinMemoryTransport{manifests: make(map[manifestKey]*nexttrust.CandidateOCIFixtureEncodedRoot), blobs: make(map[blobKey][]byte)}
	bindings := make([]nexttrust.CandidateOCIRootBinding, 0, len(bundles))
	for i := range bundles {
		x, err := nexttrust.EncodeCandidateOCIFixtureRoot(&bundles[i], &locs[i], b)
		if err != nil {
			t.Fatal(err)
		}
		bindings = append(bindings, x.Binding)
		place := locs[i].Placement
		tr.manifests[manifestKey{place, x.Binding.Manifest}] = x
		for j := range x.Blobs {
			v := &x.Blobs[j]
			tr.blobs[blobKey{place, v.Descriptor.Digest}] = v.Bytes
		}
	}
	reader, err := nexttrust.NewCandidateFixtureOCIReader(tr, bindings, b)
	if err != nil {
		t.Fatal(err)
	}
	return reader
}

type pinTestReceipts struct {
	genesis, cut, fork *nexttrust.CandidatePinReceipt
}

type issuanceFixture struct {
	signer  signing.Signer
	source  *nexttrust.CandidateFixtureReader
	input   nexttrust.CandidateFirstCutInput
	budget  nexttrust.CandidateFixtureBudget
	genesis *nexttrust.CandidatePinReceipt
	bundles []nexttrust.CandidateFixtureBundle
}

func actualIssuanceFixture(t *testing.T) *issuanceFixture {
	t.Helper()
	seed := make([]byte, signing.SoftwareSeedSize)
	if _, err := rand.Read(seed); err != nil {
		t.Fatal(err)
	}
	s, err := signing.NewSoftwareSigner(seed)
	clear(seed)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	pair, err := age.GenerateKeyPair()
	if err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	payload := nextwire.PayloadBudget{MaxBytes: testLimit, MaxItems: 128}
	b := nexttrust.CandidateFixtureBudget{MaxRecordBytes: testLimit, MaxPackBytes: testLimit, MaxTreeDepth: 4, Payload: payload, Replay: nexttrust.ReplayBudget{MaxCommits: 8, MaxVersions: 128, MaxDependencies: 128}, Material: nexttrust.CandidateFixtureMaterialBudget{MaxRequests: 1, MaxChunks: 1, MaxFetchedBytes: 1024, MaxPackBytes: testLimit}}
	gen, err := nextrepo.PrepareCandidateGenesis(ctx, s, pair.PublicKey, "owner", nextrepo.CandidateGenesisBudget{RecordBytes: testLimit, PackBytes: testLimit, TotalBytes: 4 << 20, Payload: payload})
	if err != nil {
		t.Fatal(err)
	}
	initial := nexttrust.CandidateFixtureInput{Genesis: gen.Genesis, Root: gen.Root, Grant: gen.Grant, Anchor: gen.Anchor, Snapshot: gen.Snapshot, Device: gen.Device, Identity: pair.Identity}
	genReceipt, err := nexttrust.VerifyCandidateGenesisPin(ctx, pinTestOCI(t, gen.Bundles), &initial, &gen.Coverage, b)
	if err != nil {
		t.Fatal(err)
	}
	creation := pinTestCreation(t, s, gen, &initial, b)
	bundles := append(append([]nexttrust.CandidateFixtureBundle{}, gen.Bundles...), creation.Bundle)
	source, _, err := nexttrust.BuildCandidateFixtureReader(bundles, nexttrust.CandidateFixtureReaderBudget{MaxRoots: 6, MaxObjects: 64, MaxBytes: 8 << 20})
	if err != nil {
		t.Fatal(err)
	}
	input := nexttrust.CandidateFirstCutInput{Initial: initial, InitialCoverage: gen.Coverage, Commit: creation.Locator}
	return &issuanceFixture{signer: s, source: source, input: input, budget: b, genesis: genReceipt, bundles: bundles}
}
func (f *issuanceFixture) authored(t *testing.T) *nexttrust.CandidateFirstCutPlan {
	t.Helper()
	plan, err := nextrepo.PrepareCandidateFirstCut(t.Context(), f.source, &f.input, f.signer, nexttrust.CandidateFirstCutBudget{Fixture: f.budget, MaxMaterialBytes: 1024, MaxChunks: 1, MaxPlanBytes: 4 << 20})
	if err != nil {
		t.Fatal(err)
	}
	return plan
}
func (f *issuanceFixture) receipt(t *testing.T, plan *nexttrust.CandidateFirstCutPlan) *nexttrust.CandidatePinReceipt {
	t.Helper()
	all := append(append([]nexttrust.CandidateFixtureBundle{}, f.bundles...), plan.Bundles...)
	receipt, err := nexttrust.VerifyCandidateFirstCutPin(t.Context(), pinTestOCI(t, all), &f.input, &plan.Cut, f.budget)
	if err != nil {
		t.Fatal(err)
	}
	return receipt
}
func (f *issuanceFixture) verified(t *testing.T, plan *nexttrust.CandidateFirstCutPlan) *nexttrust.VerifiedCandidateIssuance {
	t.Helper()
	p, err := nexttrust.PrepareCandidateIssuance(t.Context(), f.source, &f.input, plan, f.genesis, f.budget, 4<<20)
	if err != nil {
		t.Fatal(err)
	}
	return p
}
func actualPinReceipts(t *testing.T, wantFork bool) pinTestReceipts {
	t.Helper()
	f := actualIssuanceFixture(t)
	receipts := pinTestReceipts{genesis: f.genesis, cut: f.receipt(t, f.authored(t))}
	if wantFork {
		receipts.fork = f.receipt(t, f.authored(t))
	}
	return receipts
}

func pinTestCreation(t *testing.T, s signing.Signer, gen *nextrepo.CandidateGenesisPlan, initial *nexttrust.CandidateFixtureInput, b nexttrust.CandidateFixtureBudget) *nexttrust.CandidateCreationPlan {
	t.Helper()
	source, _, err := nexttrust.BuildCandidateFixtureReader(gen.Bundles, nexttrust.CandidateFixtureReaderBudget{MaxRoots: 5, MaxObjects: 64, MaxBytes: 4 << 20})
	if err != nil {
		t.Fatal(err)
	}
	req := &nexttrust.CandidateCreationInput{Metadata: nextwire.Metadata{Name: "pin test", MediaType: "application/octet-stream", Merge: nextwire.MergeOpaque, Tags: []string{}, Annotations: map[string]string{}}, Data: []byte("synthetic pin data")}
	plan, err := nextrepo.PrepareCandidateCreation(t.Context(), source, initial, s, req, nexttrust.CandidateCreationBudget{Fixture: b, MaxMaterialBytes: 1024, MaxChunks: 1, MaxPlanBytes: 4 << 20})
	if err != nil {
		t.Fatal(err)
	}
	return plan
}
