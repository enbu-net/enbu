package nexttrust_test

import (
	"bytes"
	"crypto/sha256"
	"errors"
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
	freshDevice, freshPair := fixtureDeviceSeed(t, 111)
	freshJoin, err := nextrepo.PrepareCandidateJoinRequest(t.Context(), authority, freshDevice.signer, freshPair.PublicKey, "fresh reader after rekey", f.budget.Fixture)
	if err != nil {
		t.Fatal(err)
	}
	bundles = append(bundles, freshJoin.Bundle)
	fresh := nexttrust.CandidateScaleStepForTest{Approval: nexttrust.CandidateReaderApproval{Join: freshJoin.Locator, ExpectedDevice: freshJoin.Device, ExpectedNonce: freshJoin.Nonce, Name: "fresh reader after rekey"}, Slot: 7, Person: nextwire.PersonID{111}, Identity: freshPair.Identity, Material: &f.creation.Version}
	steps[0].Commits = []nexttrust.CandidateFixtureLocator{f.creation.Locator}
	steps[5].ContinuingMaterial = &nexttrust.CandidateScaleMaterialReaderForTest{Device: steps[0].Approval.ExpectedDevice, Identity: steps[0].Identity, Version: f.creation.Version}
	_, locs, err := nexttrust.BuildCandidateFixtureReader(bundles, nexttrust.CandidateFixtureReaderBudget{MaxRoots: 32, MaxObjects: 256, MaxBytes: 32 << 20})
	if err != nil {
		t.Fatal(err)
	}
	r := newPublishingRegistry()
	pub, host := useFixturePublisher(t, r)
	pb := publicationBudget(len(bundles)+3*(len(steps)+3), nextfixtureoci.ReuseUploadedBlobInOperation)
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
		state.owners[nextwire.ObjectID(sha256.Sum256(raw))] = in.Initial.Anchor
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
	want := nextwire.Digest(sha256.Sum256(f.data))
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
	removal := &nexttrust.CandidateScaleRemovalRequestForTest{CompleteRekey: true, NextAdmission: &fresh, RetiredAdmission: &steps[0], Device: steps[0].Approval.ExpectedDevice, Approval: state.approvals[0], RemovedMaterial: nexttrust.CandidateScaleMaterialReaderForTest{Device: steps[0].Approval.ExpectedDevice, Identity: steps[0].Identity, Version: f.creation.Version}, ContinuingMaterial: nexttrust.CandidateScaleMaterialReaderForTest{Device: steps[5].Approval.ExpectedDevice, Identity: steps[5].Identity, Version: f.creation.Version}}
	bad := *removal
	bad.Approval[0] ^= 1
	preRemoval := len(state.published)
	if result, err := nexttrust.CandidateRemoveAfterActualScaleForTest(t.Context(), base, state.finalDelta, in, steps, state.cuts, &bad, f.device.signer, state.publish, f.budget); result != nil || !errors.Is(err, artifact.ErrAuthority) || len(state.published) != preRemoval {
		t.Fatal("stale approval accepted or wrote", result, err)
	}
	result, err := nexttrust.CandidateRemoveAfterActualScaleForTest(t.Context(), base, state.finalDelta, in, steps, state.cuts, removal, f.device.signer, state.publish, f.budget)
	if err != nil || result == nil || result.Generation != 8 || result.Pending != 1 || !result.RemovedTreeDenied || !result.ReceiptTamperDenied || result.ReceiptReopenReads == 0 || result.RemovedPrevious.Digest != want || result.ContinuingCurrent.Digest != want {
		t.Fatal(result, len(state.published), err)
	}
	t.Logf("separate opaque receipt current reopen: %d object reads/%d manifests, altered anchor/root/prior proof refused", result.ReceiptReopenReads, result.ReceiptReopenManifests)
	t.Logf("actual removed earliest admitted reader: generation8, pending%d, prior material retained, old actual tree keys denied, continuing full material verified; author%d/%d manifests, independent authority%d/%d manifests, changed tree%d, new control%d", result.Pending, result.AuthorReads, result.AuthorManifests, result.VerifyReads, result.VerifyManifests, result.TreeIntroduced, result.ControlObjects)

	if result.Rekey == nil || result.Rekey.Generation != 8 || result.Rekey.Sequence != 8 || result.Rekey.Remaining != 0 || result.Rekey.ControlObjects != 1 || !result.Rekey.OldChunkIDsAbsent || !result.Rekey.RemovedDenied || result.Rekey.Current.Digest != want {
		t.Fatal(result.Rekey)
	}
	t.Logf("actual bounded rekey complete: sequence%d same generation%d, pending%d; new DEK/chunks, exact old chunk IDs absent, old DEK denial, outside reader denied, remaining actual recipient full digest; author%d/%d manifests verify%d/%d manifests new control objects%d", result.Rekey.Sequence, result.Rekey.Generation, result.Rekey.Remaining, result.Rekey.AuthorReads, result.Rekey.AuthorManifests, result.Rekey.VerifyReads, result.Rekey.VerifyManifests, result.Rekey.ControlObjects)

	mixed := result.Rekey
	if mixed.RefreshedRosterPages != 1 || !mixed.RetiredAdmissionDenied || !mixed.RemovedDeniedAfterFresh || mixed.FreshAdmission == nil || mixed.FreshAdmission.Generation != 9 || mixed.FreshAdmission.Live != 1 || mixed.FreshAdmission.History != 1 || mixed.FreshAdmission.Material == nil || mixed.FreshAdmission.Material.Digest != want {
		t.Fatal("fresh reader after verified current baseline", mixed)
	}
	t.Logf("actual fresh distinct admission after rekey: complete current roster refresh%d page, previously removed identity still denied, gen%d, new recipient exact full material; author%d/%d manifests verify%d/%d manifests", mixed.RefreshedRosterPages, mixed.FreshAdmission.Generation, mixed.FreshAdmission.AuthorReads, mixed.FreshAdmission.AuthorManifests, mixed.FreshAdmission.VerifyReads, mixed.FreshAdmission.VerifyManifests)

}
