//go:build fixture

package nexttrust

import (
	"bytes"
	"os"
	"reflect"
	"slices"
	"testing"

	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
)

type streamedMultiFixture struct {
	w               nextwire.WorkspaceID
	s               nextwire.ScopeID
	spool           *streamMaterialDiskFixture
	blobs           []*nextwire.BlobMaterial
	b               CandidateCreationBudget
	oci             CandidateOCIBudget
	record, changes []byte
	owner           nextwire.RecordRef
}

func newStreamedMultiFixture(t *testing.T, share bool) *streamedMultiFixture {
	t.Helper()
	a, b := nextwire.MaterialChunkBytes+3, uint64(131077)
	total := a + b
	if share {
		total += a
	}
	f := &streamedMultiFixture{w: nextwire.WorkspaceID{1}, s: nextwire.ScopeID{2}, spool: &streamMaterialDiskFixture{dir: t.TempDir()}, b: streamFixtureBudget(total), oci: CandidateOCIBudget{MaxRoots: 1, MaxManifestBytes: 1 << 20, MaxObjectsPerRoot: 128}}
	f.b.Fixture.MaxRecordBytes = 1 << 20
	f.b.Fixture.Payload = nextwire.PayloadBudget{MaxBytes: 1 << 20, MaxItems: 4096}
	f.b.Fixture.Material.MaxRequests = 2
	for _, n := range []uint64{a, b} {
		blob, e := candidateAuthorStreamedMaterial(t.Context(), f.w, f.s, &streamFixturePattern{left: n}, n, f.spool, f.b)
		if e != nil || blob == nil {
			t.Fatal(e)
		}
		t.Cleanup(func() { clear(blob.DEK) })
		f.blobs = append(f.blobs, blob)
	}
	if bytes.Equal(f.blobs[0].DEK, f.blobs[1].DEK) {
		t.Fatal("independent materials have same key")
	}
	if share {
		// A separate signed artifact can reference the same exact existing
		// encrypted material. Verify it again, count repeat fetches, but do
		// not duplicate root layers. This is not a production reuse policy.
		f.blobs = append(f.blobs, f.blobs[0])
		f.b.Fixture.Material.MaxRequests++
	}
	f.record, f.changes, f.owner = streamedDescriptorTestMultiPrefix(t, f.w, f.s, f.blobs, f.b)
	return f
}
func (f *streamedMultiFixture) observation(t *testing.T) []candidateStreamMaterialReadback {
	t.Helper()
	prevReads, prevBytes := f.spool.reads, f.spool.readBytes
	got, e := candidateObserveStreamedMaterials(t.Context(), f.w, f.s, f.spool, f.blobs, f.b)
	if e != nil || len(got) != len(f.blobs) {
		t.Fatal(e)
	}
	reads, wireBytes := 0, uint64(0)
	for i, blob := range f.blobs {
		o := &got[i]
		if !o.complete || o.size != blob.Size || o.digest != blob.SHA256 || len(o.ordered) != len(blob.Chunks) {
			t.Fatal("incomplete observation")
		}
		for j, d := range o.ordered {
			if d.Object != blob.Chunks[j] {
				t.Fatal("material order")
			}
			info, e := os.Stat(f.spool.path(d.Object))
			if e != nil || info.Size() != int64(d.Bytes) {
				t.Fatal("actual spool wire size", e)
			}
			reads++
			wireBytes += d.Bytes
		}
	}
	if f.spool.reads-prevReads != reads || f.spool.readBytes-prevBytes != wireBytes {
		t.Fatal("aggregate actual reads")
	}
	return got
}
func (f *streamedMultiFixture) legacy(t *testing.T) (CandidateFixtureLocator, *CandidateOCIFixtureEncodedRoot) {
	t.Helper()
	objects := [][]byte{f.record, f.changes}
	seen := map[nextwire.ObjectID]bool{}
	for _, blob := range f.blobs {
		for _, id := range blob.Chunks {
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
	}
	bundle := CandidateFixtureBundle{Role: CandidateFixtureCommitRoot, Owner: f.owner, Objects: objects}
	_, locs, e := BuildCandidateFixtureReader([]CandidateFixtureBundle{bundle}, CandidateFixtureReaderBudget{MaxRoots: 1, MaxObjects: f.b.MaxChunks + 2, MaxBytes: f.b.MaxPlanBytes})
	if e != nil || len(locs) != 1 {
		t.Fatal(e)
	}
	encoded, e := EncodeCandidateOCIFixtureRoot(&bundle, &locs[0], f.oci)
	if e != nil {
		t.Fatal(e)
	}
	return locs[0], encoded
}
func TestCandidateStreamedMultiDescriptorExactEquivalence(t *testing.T) {
	t.Parallel()
	for _, share := range []bool{false, true} {
		name := "independent"
		if share {
			name = "shared-positions"
		}
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newStreamedMultiFixture(t, share)
			observed := f.observation(t)
			root, e := candidateDescribeObservedStreamedCommitRoots(f.owner, f.record, f.changes, observed, f.b, f.oci)
			if e != nil || root == nil {
				t.Fatal(e)
			}
			loc, legacy := f.legacy(t)
			if root.locator != loc || root.matches(&legacy.Binding, &legacy.Manifest) != nil || !bytes.Equal(root.encoding.wire, legacy.ManifestBytes) || !reflect.DeepEqual(root.encoding.manifest, legacy.Manifest) {
				t.Fatal("legacy semantic or physical mismatch")
			}
			for i, layer := range root.layers {
				if !reflect.DeepEqual(layer, legacy.Blobs[i+1].Descriptor) || root.inventory[i].Bytes != uint64(len(legacy.Blobs[i+1].Bytes)) {
					t.Fatal("exact layer order or size")
				}
			}
			if len(root.inventory) != 5 || len(root.layers) != 5 {
				t.Fatal("unique inventory count")
			}
			if share && !slices.Equal(observed[0].ordered, observed[2].ordered) {
				t.Fatal("shared references")
			}
			swapped := slices.Clone(observed)
			swapped[0], swapped[1] = swapped[1], swapped[0]
			changed, e := candidateDescribeObservedStreamedCommitRoots(f.owner, f.record, f.changes, swapped, f.b, f.oci)
			if e != nil || changed.locator != root.locator || changed.matches(&root.encoding.binding, &root.encoding.manifest) == nil {
				t.Fatal("order physical binding", e)
			}
			positions := 0
			for _, o := range observed {
				positions += len(o.ordered)
			}
			t.Logf("materials%d independently read positions%d unique layers%d manifest%d", len(observed), positions, len(root.layers), len(root.encoding.wire))
		})
	}
}

func TestCandidateStreamedMultiDescriptorRejectsAggregateAndPartial(t *testing.T) {
	t.Parallel()
	f := newStreamedMultiFixture(t, false)
	observed := f.observation(t)
	total := f.blobs[0].Size + f.blobs[1].Size
	wireTotal := uint64(0)
	for _, o := range observed {
		for _, d := range o.ordered {
			wireTotal += d.Bytes
		}
	}
	cases := []struct {
		name   string
		adjust func(*CandidateCreationBudget)
	}{
		{"requests", func(b *CandidateCreationBudget) { b.Fixture.Material.MaxRequests = 1 }},
		{"total-plaintext", func(b *CandidateCreationBudget) { b.MaxMaterialBytes = int(total - 1) }},
		{"total-fetched", func(b *CandidateCreationBudget) { b.Fixture.Material.MaxFetchedBytes = total - 1 }},
		{"total-chunks", func(b *CandidateCreationBudget) { b.MaxChunks = 2 }},
		{"verifier-chunks", func(b *CandidateCreationBudget) { b.Fixture.Material.MaxChunks = 2 }},
		{"total-ciphertext-occurrences", func(b *CandidateCreationBudget) { b.MaxPlanBytes = int(wireTotal - 1) }},
	}
	// Sequentially reuse the same actual spool/counters; each budget
	// still independently exercises both observation and descriptor APIs.
	for _, tc := range cases {
		b := f.b
		tc.adjust(&b)
		if got, e := candidateObserveStreamedMaterials(t.Context(), f.w, f.s, f.spool, f.blobs, b); got != nil || e == nil {
			t.Errorf("%s aggregate observation accepted", tc.name)
		}
		if root, e := candidateDescribeObservedStreamedCommitRoots(f.owner, f.record, f.changes, observed, b, f.oci); root != nil || e == nil {
			t.Errorf("%s aggregate descriptor accepted", tc.name)
		}
	}

	// Independently complete all materials exactly at cumulative plaintext,
	// count and wire budget; the physical root has additional prefix/index bytes.
	exact := f.b
	exact.MaxMaterialBytes = int(total)
	exact.MaxChunks = 3
	exact.Fixture.Material.MaxFetchedBytes = total
	exact.Fixture.Material.MaxChunks = 3
	exact.MaxPlanBytes = int(wireTotal)
	if got, e := candidateObserveStreamedMaterials(t.Context(), f.w, f.s, f.spool, f.blobs, exact); e != nil || len(got) != 2 {
		t.Fatal("exact aggregate boundary", e)
	}
	if root, e := candidateDescribeObservedStreamedCommitRoots(f.owner, f.record, f.changes, observed, exact, f.oci); root != nil || e == nil {
		t.Fatal("prefix/index unaccounted")
	}
	for _, mutate := range []func(*candidateStreamMaterialReadback){
		func(o *candidateStreamMaterialReadback) { o.complete = false },
		func(o *candidateStreamMaterialReadback) { o.workspace[0] ^= 1 },
		func(o *candidateStreamMaterialReadback) { o.scope[0] ^= 1 },
		func(o *candidateStreamMaterialReadback) { o.ordered[0].Object = observed[0].ordered[0].Object },
		func(o *candidateStreamMaterialReadback) { o.ordered[0].Bytes = ^uint64(0) },
	} {
		bad := slices.Clone(observed)
		bad[1].ordered = slices.Clone(bad[1].ordered)
		mutate(&bad[1])
		if root, e := candidateDescribeObservedStreamedCommitRoots(f.owner, f.record, f.changes, bad, f.b, f.oci); root != nil || e == nil {
			t.Fatal("mixed/contradictory material accepted")
		}
	}
	// Missing second material after the first fully completed does not
	// return the first proof. The first two actual Pack reads occurred.
	if e := os.Remove(f.spool.path(f.blobs[1].Chunks[0])); e != nil {
		t.Fatal(e)
	}
	before := f.spool.reads
	if got, e := candidateObserveStreamedMaterials(t.Context(), f.w, f.s, f.spool, f.blobs, f.b); got != nil || e == nil || f.spool.reads-before != 3 {
		t.Fatal("partial/missing actual readback", e)
	}
}
