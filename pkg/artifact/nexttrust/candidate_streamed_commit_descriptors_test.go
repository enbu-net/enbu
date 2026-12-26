//go:build fixture

package nexttrust

import (
	"bytes"
	"crypto/sha256"
	"io"
	"os"
	"reflect"
	"slices"
	"testing"

	"github.com/enbu-net/enbu/pkg/age"
	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/internal/nextcandidate"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
	"github.com/enbu-net/enbu/pkg/signing"
	ocispec "github.com/opencontainers/image-spec/specs-go/v1"
)

type streamedDescriptorTestFixture struct {
	w               nextwire.WorkspaceID
	s               nextwire.ScopeID
	spool           *streamMaterialDiskFixture
	blob            *nextwire.BlobMaterial
	observed        candidateStreamMaterialReadback
	record, changes []byte
	owner           nextwire.RecordRef
	b               CandidateCreationBudget
	oci             CandidateOCIBudget
}

// Genuine synthetic test-only signed Commit and encrypted Changes
// referencing the streamed material. Anchor is a synthetic reference,
// not accepted authority proof. No new production authoring flow.
func streamedDescriptorTestPrefix(t *testing.T, w nextwire.WorkspaceID, s nextwire.ScopeID, blob *nextwire.BlobMaterial, b CandidateCreationBudget) ([]byte, []byte, nextwire.RecordRef) {
	t.Helper()
	return streamedDescriptorTestMultiPrefix(t, w, s, []*nextwire.BlobMaterial{blob}, b)
}

func streamedDescriptorTestMultiPrefix(t *testing.T, w nextwire.WorkspaceID, s nextwire.ScopeID, blobs []*nextwire.BlobMaterial, b CandidateCreationBudget) ([]byte, []byte, nextwire.RecordRef) {
	t.Helper()
	signer, e := signing.NewSoftwareSigner(bytes.Repeat([]byte{207}, signing.SoftwareSeedSize))
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { _ = signer.Close() })
	pair, e := age.GenerateKeyPair()
	if e != nil {
		t.Fatal(e)
	}
	cardWire, id, e := nextwire.EncodeDeviceCard(signer.Public(), pair.PublicKey, b.Fixture.MaxRecordBytes)
	if e != nil {
		t.Fatal(e)
	}
	card, got, e := nextwire.DecodeDeviceCard(cardWire, b.Fixture.MaxRecordBytes)
	if e != nil || got != id {
		t.Fatal(e)
	}
	anchor := nextwire.RecordRef{Statement: nextwire.StatementID{41}, Object: nextwire.ObjectID{42}}
	ch := &nextwire.ChangesPayload{ObservedAnchor: anchor, Edits: make([]nextwire.Edit, 0, len(blobs))}
	for i, blob := range blobs {
		creation := &nextwire.Creation{Anchor: anchor, Nonce: artifact.ID{43 + byte(i)}}
		val := &nextwire.ArtifactValue{Metadata: nextwire.Metadata{Name: "synthetic streamed descriptor", MediaType: "application/octet-stream", Merge: nextwire.MergeOpaque, Tags: []string{}, Annotations: map[string]string{}}, Material: nextwire.ArtifactMaterial{Blob: blob}}
		ch.Edits = append(ch.Edits, nextwire.Edit{Artifact: nextwire.CreatedArtifactID(*creation), Create: creation, Observed: []nextwire.VersionID{}, Value: val})
	}

	plain, e := nextwire.EncodeChangesPayload(ch, b.Fixture.Payload)
	if e != nil {
		t.Fatal(e)
	}
	defer clear(plain)
	key := bytes.Repeat([]byte{0x65}, 32)
	defer clear(key)
	changes, changesID, e := nextcandidate.SealPack(w, s, nextwire.Changes, key, plain, b.Fixture.Payload.MaxBytes, b.Fixture.MaxPackBytes)
	if e != nil {
		t.Fatal(e)
	}
	body, _, e := nextwire.EncodeCommitBody(w, s, anchor, id, changesID, b.Fixture.MaxRecordBytes)
	if e != nil {
		t.Fatal(e)
	}
	sig, e := nextwire.SignStatement(nextwire.CommitStatement, body, card, signer, b.Fixture.MaxRecordBytes)
	if e != nil {
		t.Fatal(e)
	}
	record, ref, e := nextwire.EncodeCommitEnvelope(body, sig, b.Fixture.MaxRecordBytes)
	if e != nil {
		t.Fatal(e)
	}
	checked, e := nextwire.DecodeCommit(record, b.Fixture.MaxRecordBytes)
	if e != nil || checked.Ref != ref || nextwire.VerifyStatementSignature(nextwire.CommitStatement, checked.Body, checked.Signature, card, b.Fixture.MaxRecordBytes) != nil {
		t.Fatal("synthetic record signature", e)
	}
	// Independent actual Changes decrypt verifies this synthetic
	// fixture really references the material; the structural descriptor
	// helper does not itself make an encrypted payload/signing claim.
	p, gotChanges, e := nextwire.DecodePack(changes, b.Fixture.MaxPackBytes)
	if e != nil || gotChanges != changesID {
		t.Fatal(e)
	}
	decrypted, e := candidateOpenPack(p, key, b.Fixture.Payload.MaxBytes)
	if e != nil {
		t.Fatal(e)
	}
	defer clear(decrypted)
	decoded, e := nextwire.DecodeChangesPayload(decrypted, b.Fixture.Payload)
	if e != nil || len(decoded.Edits) != len(blobs) {
		t.Fatal(e)
	}
	for i, blob := range blobs {
		if decoded.Edits[i].Artifact != ch.Edits[i].Artifact || decoded.Edits[i].Value == nil || decoded.Edits[i].Value.Material.Blob == nil {
			t.Fatal("exact signed edit order/identity")
		}
		observed := decoded.Edits[i].Value.Material.Blob
		defer clear(observed.DEK)
		if observed.Size != blob.Size || observed.SHA256 != blob.SHA256 || !slices.Equal(observed.Chunks, blob.Chunks) || !bytes.Equal(observed.DEK, blob.DEK) {
			t.Fatal("fixture Changes do not reference exact streamed material")
		}
	}

	return record, changes, ref
}

func newStreamedDescriptorTestFixture(t *testing.T, repeated bool) *streamedDescriptorTestFixture {
	t.Helper()
	n := nextwire.MaterialChunkBytes + 3
	if repeated {
		n = nextwire.MaterialChunkBytes
	}
	f := &streamedDescriptorTestFixture{w: nextwire.WorkspaceID{1}, s: nextwire.ScopeID{2}, spool: &streamMaterialDiskFixture{dir: t.TempDir()}, b: streamFixtureBudget(n), oci: CandidateOCIBudget{MaxRoots: 1, MaxManifestBytes: 1 << 20, MaxObjectsPerRoot: 128}}
	f.b.Fixture.MaxRecordBytes = 1 << 20
	f.b.Fixture.Payload = nextwire.PayloadBudget{MaxBytes: 1 << 20, MaxItems: 4096}
	var e error
	f.blob, e = candidateAuthorStreamedMaterial(t.Context(), f.w, f.s, &streamFixturePattern{left: n}, n, f.spool, f.b)
	if e != nil || f.blob == nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { clear(f.blob.DEK) })
	if repeated {
		h := sha256.New()
		buf := make([]byte, 64<<10)
		for range 2 {
			if _, e = io.CopyBuffer(h, &streamFixturePattern{left: n}, buf); e != nil {
				t.Fatal(e)
			}
		}
		f.blob.Size = 2 * n
		f.blob.Chunks = append(f.blob.Chunks, f.blob.Chunks[0])
		copy(f.blob.SHA256[:], h.Sum(nil))
		f.b.MaxMaterialBytes = int(2 * n)
		f.b.MaxPlanBytes = int(2*n) + (1 << 20)
		f.b.Fixture.Material.MaxFetchedBytes = 2 * n
	}
	reads := f.spool.reads
	f.observed, e = observeCandidateStreamMaterialDescriptors(t.Context(), f.w, f.s, f.spool, f.blob, f.b)
	if e != nil || !f.observed.complete || len(f.observed.ordered) != len(f.blob.Chunks) || f.spool.reads-reads != len(f.blob.Chunks) || f.observed.size != f.blob.Size || f.observed.digest != f.blob.SHA256 {
		t.Fatal("actual fresh inventory", e)
	}
	f.record, f.changes, f.owner = streamedDescriptorTestPrefix(t, f.w, f.s, f.blob, f.b)
	return f
}
func (f *streamedDescriptorTestFixture) describe(t *testing.T) *candidateStreamedCommitDescriptorRoot {
	t.Helper()
	root, e := candidateDescribeObservedStreamedCommitRoot(f.owner, f.record, f.changes, &f.observed, f.b, f.oci)
	if e != nil || root == nil {
		t.Fatal(e)
	}
	return root
}

// Legacy comparator loads all exact raw bytes only in this small test;
// the new descriptor result carries no whole ciphertext inventory.
func (f *streamedDescriptorTestFixture) legacy(t *testing.T, reverse bool) (CandidateFixtureLocator, *CandidateOCIFixtureEncodedRoot) {
	t.Helper()
	objects := [][]byte{f.record, f.changes}
	seen := map[nextwire.ObjectID]bool{}
	for _, id := range f.blob.Chunks {
		if seen[id] {
			continue
		}
		seen[id] = true
		raw, e := os.ReadFile(f.spool.path(id))
		if e != nil {
			t.Fatal(e)
		}
		objects = append(objects, raw)
	}
	if reverse {
		slices.Reverse(objects)
	}
	bundle := &CandidateFixtureBundle{Role: CandidateFixtureCommitRoot, Owner: f.owner, Objects: objects}
	_, locs, e := BuildCandidateFixtureReader([]CandidateFixtureBundle{*bundle}, CandidateFixtureReaderBudget{MaxRoots: 1, MaxObjects: f.b.MaxChunks + 2, MaxBytes: f.b.MaxPlanBytes})
	if e != nil || len(locs) != 1 {
		t.Fatal(e)
	}
	encoded, e := EncodeCandidateOCIFixtureRoot(bundle, &locs[0], f.oci)
	if e != nil {
		t.Fatal(e)
	}
	return locs[0], encoded
}
func TestCandidateStreamedDescriptorLegacyExactEquivalence(t *testing.T) {
	t.Parallel()
	for _, repeat := range []bool{false, true} {
		name := "distinct"
		if repeat {
			name = "repeated-full"
		}
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newStreamedDescriptorTestFixture(t, repeat)
			root := f.describe(t)
			loc, legacy := f.legacy(t, false)
			if root.locator != loc || root.matches(&legacy.Binding, &legacy.Manifest) != nil || !bytes.Equal(root.encoding.wire, legacy.ManifestBytes) || !reflect.DeepEqual(root.encoding.manifest, legacy.Manifest) || len(root.layers) != len(legacy.Blobs)-1 {
				t.Fatal("legacy locator/physical manifest mismatch")
			}
			for i, layer := range root.layers {
				if !reflect.DeepEqual(layer, legacy.Blobs[i+1].Descriptor) || root.inventory[i].Bytes != uint64(len(legacy.Blobs[i+1].Bytes)) {
					t.Fatal("descriptor order/size mismatch")
				}
			}
			if repeat && (len(f.observed.ordered) != 2 || len(root.inventory) != 3 || f.observed.ordered[0] != f.observed.ordered[1]) {
				t.Fatal("material refs collapsed or duplicate root layer")
			}
			otherLoc, otherLegacy := f.legacy(t, true)
			if otherLoc != loc || otherLegacy.Binding.Manifest == legacy.Binding.Manifest {
				t.Fatal("legacy logical/physical order distinction")
			}
			reversed := slices.Clone(root.layers)
			slices.Reverse(reversed)
			enc, e := candidateEncodeFixtureOCIManifest(&loc, reversed, f.oci)
			if e != nil || enc.binding != otherLegacy.Binding || !bytes.Equal(enc.wire, otherLegacy.ManifestBytes) {
				t.Fatal("reordered physical differential", e)
			}
			if root.matches(&otherLegacy.Binding, &otherLegacy.Manifest) == nil {
				t.Fatal("wrong physical order accepted against expected binding")
			}
			t.Logf("material positions%d unique root layers%d manifest bytes%d expected physical binding exact", len(f.observed.ordered), len(root.inventory), len(root.encoding.wire))
		})
	}
}

func TestCandidateStreamedDescriptorRejectsMismatchAndUnverifiedStage(t *testing.T) {
	t.Parallel()
	f := newStreamedDescriptorTestFixture(t, false)
	root := f.describe(t)
	badOwner := f.owner
	badOwner.Statement[0] ^= 1
	if v, e := candidateDescribeObservedStreamedCommitRoot(badOwner, f.record, f.changes, &f.observed, f.b, f.oci); v != nil || e == nil {
		t.Fatal("wrong owner")
	}
	badOwner = f.owner
	badOwner.Object[0] ^= 1
	if v, e := candidateDescribeObservedStreamedCommitRoot(badOwner, f.record, f.changes, &f.observed, f.b, f.oci); v != nil || e == nil {
		t.Fatal("wrong owner object")
	}
	if v, e := candidateDescribeObservedStreamedCommitRoot(f.owner, f.record, f.changes[:len(f.changes)-1], &f.observed, f.b, f.oci); v != nil || e == nil {
		t.Fatal("bad Changes physical bytes")
	}
	p, e := nextwire.DecodeCommit(f.record, f.b.Fixture.MaxRecordBytes)
	if e != nil || p.Ref != f.owner {
		t.Fatal(e)
	}
	bad := f.observed
	bad.complete = false
	if v, e := candidateDescribeObservedStreamedCommitRoot(f.owner, f.record, f.changes, &bad, f.b, f.oci); v != nil || e == nil {
		t.Fatal("unverified readback accepted")
	}
	bad = f.observed
	bad.scope[0] ^= 1
	if v, e := candidateDescribeObservedStreamedCommitRoot(f.owner, f.record, f.changes, &bad, f.b, f.oci); v != nil || e == nil {
		t.Fatal("foreign scope accepted")
	}
	bad = f.observed
	bad.ordered = slices.Clone(bad.ordered)
	bad.ordered[1] = bad.ordered[0]
	if v, e := candidateDescribeObservedStreamedCommitRoot(f.owner, f.record, f.changes, &bad, f.b, f.oci); v != nil || e == nil {
		t.Fatal("short final duplicate accepted")
	}
	bad = f.observed
	bad.ordered = slices.Clone(bad.ordered)
	bad.ordered[0].Bytes = 0
	if v, e := candidateDescribeObservedStreamedCommitRoot(f.owner, f.record, f.changes, &bad, f.b, f.oci); v != nil || e == nil {
		t.Fatal("zero descriptor accepted")
	}
	bad = f.observed
	bad.ordered = slices.Clone(bad.ordered)
	bad.ordered[0].Object = f.owner.Object
	if v, e := candidateDescribeObservedStreamedCommitRoot(f.owner, f.record, f.changes, &bad, f.b, f.oci); v != nil || e == nil {
		t.Fatal("prefix/material duplicate accepted")
	}
	badBinding := root.encoding.binding
	badBinding.Locator.Role = CandidateFixtureSnapshotRoot
	if root.matches(&badBinding, &root.encoding.manifest) == nil {
		t.Fatal("wrong role binding")
	}
	badBinding = root.encoding.binding
	badBinding.Locator.Manifest[0] ^= 1
	if root.matches(&badBinding, &root.encoding.manifest) == nil {
		t.Fatal("wrong logical binding")
	}
	badBinding = root.encoding.binding
	badBinding.Manifest[0] ^= 1
	if root.matches(&badBinding, &root.encoding.manifest) == nil {
		t.Fatal("wrong physical binding")
	}
	badManifest := root.encoding.manifest
	badManifest.Size++
	if root.matches(&root.encoding.binding, &badManifest) == nil {
		t.Fatal("wrong physical manifest size")
	}
	if _, e := candidateStreamedDescriptorLocator(f.owner, root.inventory[1:], f.b.MaxPlanBytes, f.b.MaxChunks+2, f.oci); e == nil {
		t.Fatal("missing root owner descriptor")
	}
	if _, e := candidateStreamedDescriptorLocator(f.owner, root.inventory, 1, f.b.MaxChunks+2, f.oci); e == nil {
		t.Fatal("aggregate root budget")
	}
	dupe := append(slices.Clone(root.inventory), root.inventory[0])
	if _, e := candidateStreamedDescriptorLocator(f.owner, dupe, f.b.MaxPlanBytes, f.b.MaxChunks+2, f.oci); e == nil {
		t.Fatal("duplicate root descriptor")
	}
	tooBig := slices.Clone(root.inventory)
	tooBig[0].Bytes = ^uint64(0)
	if _, e := candidateStreamedDescriptorLocator(f.owner, tooBig, f.b.MaxPlanBytes, f.b.MaxChunks+2, f.oci); e == nil {
		t.Fatal("overflow descriptor")
	}
	if _, e := candidateStreamedOCILayers(tooBig); e == nil {
		t.Fatal("OCI size overflow")
	}
	badLayers := slices.Clone(root.layers)
	badLayers[0].Size++
	if _, e := candidateEncodeFixtureOCIManifest(&root.locator, badLayers, f.oci); e == nil {
		t.Fatal("incorrect size/index")
	}
	badLayers = []ocispec.Descriptor{root.layers[0], root.layers[0]}
	if _, e := candidateEncodeFixtureOCIManifest(&root.locator, badLayers, f.oci); e == nil {
		t.Fatal("duplicate/partial OCI layers")
	}
	path := f.spool.path(f.blob.Chunks[1])
	raw, e := os.ReadFile(path)
	if e != nil {
		t.Fatal(e)
	}
	if e = os.WriteFile(path, raw[:len(raw)-1], 0o600); e != nil {
		t.Fatal(e)
	}
	if got, e := observeCandidateStreamMaterialDescriptors(t.Context(), f.w, f.s, f.spool, f.blob, f.b); e == nil || got.complete || len(got.ordered) != 0 {
		t.Fatal("partial corrupted inventory returned")
	}
	if e = os.Remove(path); e != nil {
		t.Fatal(e)
	}
	if got, e := observeCandidateStreamMaterialDescriptors(t.Context(), f.w, f.s, f.spool, f.blob, f.b); e == nil || got.complete || len(got.ordered) != 0 {
		t.Fatal("partial missing inventory returned")
	}
	// Existing structural manifest remains an observation, never a
	// current availability assertion. A new actual readback failed.
	if root.matches(&root.encoding.binding, &root.encoding.manifest) != nil {
		t.Fatal("pure structural identity unexpectedly changed")
	}
	if e = os.WriteFile(path, raw, 0o600); e != nil {
		t.Fatal(e)
	}
	if got, e := observeCandidateStreamMaterialDescriptors(t.Context(), f.w, f.s, f.spool, f.blob, f.b); e != nil || !got.complete || !slices.Equal(got.ordered, f.observed.ordered) {
		t.Fatal("restored exact descriptors", e)
	}
}
