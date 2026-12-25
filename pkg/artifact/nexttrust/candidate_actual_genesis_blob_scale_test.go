package nexttrust_test

import (
	"bytes"
	"crypto/sha512"
	"fmt"
	"testing"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/nextfixtureoci"
	"github.com/enbu-net/enbu/pkg/artifact/nextrepo"
	"github.com/enbu-net/enbu/pkg/artifact/nexttrust"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
	"github.com/opencontainers/go-digest"
)

func TestCandidateActualGenesisBlobAndSixScaleAdmissions(t *testing.T) {
	t.Parallel()
	f := buildActualCutAuthor(t, true)
	in := &nexttrust.CandidateScaleAdmissionForTestInput{Initial: f.input.Initial, Coverage: f.input.InitialCoverage}
	authority := &nexttrust.CandidateJoinAuthority{Genesis: in.Initial.Genesis, Grant: in.Initial.Grant.Owner, RootWire: f.bundles[0].Objects[0], GrantWire: f.bundles[1].Objects[0], AuthorityCard: f.bundles[1].Objects[1]}
	bundles := append([]nexttrust.CandidateFixtureBundle(nil), f.bundles...)
	steps := make([]nexttrust.CandidateScaleStepForTest, 6)
	for i := range steps {
		d, p := fixtureDeviceSeed(t, byte(90+i))
		name := fmt.Sprintf("actual genesis candidate member %d", i)
		j, err := nextrepo.PrepareCandidateJoinRequest(t.Context(), authority, d.signer, p.PublicKey, name, f.budget.Fixture)
		if err != nil {
			t.Fatal(err)
		}
		steps[i] = nexttrust.CandidateScaleStepForTest{Approval: nexttrust.CandidateReaderApproval{Join: j.Locator, ExpectedDevice: j.Device, ExpectedNonce: j.Nonce, Name: name}, Slot: uint64(i + 1), Person: nextwire.PersonID{byte(90 + i)}, Identity: p.Identity, Material: &f.creation.Version}
		bundles = append(bundles, j.Bundle)
	}
	steps[0].Commits = []nexttrust.CandidateFixtureLocator{f.creation.Locator}
	steps[5].ContinuingMaterial = &nexttrust.CandidateScaleMaterialReaderForTest{Device: steps[0].Approval.ExpectedDevice, Identity: steps[0].Identity, Version: f.creation.Version}
	_, locs, err := nexttrust.BuildCandidateFixtureReader(bundles, nexttrust.CandidateFixtureReaderBudget{MaxRoots: 32, MaxObjects: 256, MaxBytes: 32 << 20})
	if err != nil {
		t.Fatal(err)
	}
	r := newPublishingRegistry()
	pub, host := useFixturePublisher(t, r)
	pb := publicationBudget(len(bundles)+3*len(steps), nextfixtureoci.ReuseUploadedBlobInOperation)
	initialReceipt, err := pub.Publish(t.Context(), bundles, locs, pb)
	if err != nil {
		t.Fatal(err)
	}
	base, err := nextfixtureoci.NewLocalReader(host, testControlRepo, testDataRepo, initialReceipt.Bindings, pb.Roots)
	if err != nil {
		t.Fatal(err)
	}
	state := &scaleSeriesPublication{t: t, pub: pub, host: host, budget: pb, bindings: initialReceipt.Bindings, routes: []nexttrust.CandidateDeltaControlBinding{{Full: in.Initial.Anchor, Owned: in.Initial.Anchor}}, owners: make(map[nextwire.ObjectID]nexttrust.CandidateFixtureLocator)}
	for _, raw := range f.bundles[2].Objects {
		state.owners[nextwire.ObjectID(sha512.Sum384(raw))] = in.Initial.Anchor
	}
	delta, err := nexttrust.NewCandidateDeltaFixtureReader(base, state.routes, 0)
	if err != nil {
		t.Fatal(err)
	}
	chunks := f.creation.Bundle.Objects[2:]
	if len(chunks) != 2 {
		t.Fatal("expected two exact material chunks")
	}
	for _, raw := range chunks {
		if r.blobUploadCount("/v2/"+testDataRepo+"/blobs/"+digest.FromBytes(raw).String()) != 1 {
			t.Fatal("initial material upload count")
		}
	}
	initialCounts := r.publicationCounts()
	out, err := nexttrust.CandidateRunActualScaleSeriesForTest(t.Context(), base, delta, in, steps, f.device.signer, func(p *nexttrust.CandidateScaleAdmissionPlanForTest) (*nexttrust.CandidateDeltaFixtureReader, error) {
		for _, raw := range chunks {
			found := false
			for _, object := range p.Bundles[1].Objects {
				if bytes.Equal(object, raw) {
					found = true
					break
				}
			}
			if !found {
				return nil, fmt.Errorf("unchanged exact material absent from new Snapshot")
			}
		}
		return state.publish(p)
	}, f.budget)
	if err != nil || out == nil || len(out.Steps) != 6 {
		t.Fatal(out, len(state.published), err)
	}
	want := artifact.Digest(sha512.Sum384(f.data))
	var materialReads, materialManifests int
	var materialBytes uint64
	for i, s := range out.Steps {
		if s.Generation != uint64(i+2) || s.Live != 1 || s.History != 1 || s.Material == nil || s.Material.Version != f.creation.Version || s.Material.Digest != want || s.Material.VerifiedBytes != uint64(len(f.data)) || s.Material.FetchedChunks != 2 {
			t.Fatal(i, s)
		}
		materialReads += s.MaterialReads
		materialManifests += s.MaterialManifests
		materialBytes += s.Material.FetchedChunkBytes
	}
	for _, raw := range chunks {
		if r.blobUploadCount("/v2/"+testDataRepo+"/blobs/"+digest.FromBytes(raw).String()) != 1 {
			t.Fatal("unchanged material uploaded again")
		}
	}
	last := out.Steps[5]
	if last.ContinuingMaterial == nil || last.ContinuingMaterial.Digest != want || last.ContinuingMaterial.VerifiedBytes != uint64(len(f.data)) || last.ContinuingMaterial.FetchedChunks != 2 {
		t.Fatal("earliest member current material", last)
	}
	wireBytes := 0
	for _, raw := range chunks {
		wireBytes += len(raw)
	}
	c := r.publicationCounts()
	t.Logf("real authored single-owner genesis + 4MiB+17 blob + six actual admissions: both exact original ciphertext chunks referenced by all six Snapshots, each chunk uploaded once across initial publication+admissions; six independent recipient full plaintext reads %d bytes verified, %d covered chunk plaintext bytes (%d exact material-object wire bytes), %d objects/%d manifests separate material readback; earliest admitted reader final %d objects/%d manifests; new publication HEAD%d POST%d blobPUT%d manifestPUT%d first/last bytes %d/%d", 6*len(f.data), materialBytes, 6*wireBytes, materialReads, materialManifests, last.ContinuingMaterialReads, last.ContinuingMaterialManifests, c.heads-initialCounts.heads, c.posts-initialCounts.posts, c.blobPuts-initialCounts.blobPuts, c.manifestPuts-initialCounts.manifestPuts, state.published[0].UploadedBytes, state.published[5].UploadedBytes)
}
