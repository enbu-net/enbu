//go:build fixture

package nexttrust_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"slices"
	"testing"

	"github.com/enbu-net/enbu/pkg/artifact/nextrepo"
	"github.com/enbu-net/enbu/pkg/artifact/nexttrust"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
	"github.com/opencontainers/go-digest"
	ocispec "github.com/opencontainers/image-spec/specs-go/v1"
)

// Explicit read-only capability: no PutMaterial implementation.
type streamedReopenReadSpool struct{ store *streamedCreateSpool }

func (s *streamedReopenReadSpool) ReadMaterial(ctx context.Context, id nextwire.ObjectID, limit int) ([]byte, error) {
	return s.store.ReadMaterial(ctx, id, limit)
}

func stagedStreamedInput(t *testing.T, p *nexttrust.CandidatePreparedStreamedEdits) *nexttrust.CandidateStreamedStagedInput {
	t.Helper()
	r, c, e := p.Records()
	if e != nil {
		t.Fatal(e)
	}
	binding, m, e := p.Manifest()
	if e != nil {
		t.Fatal(e)
	}
	versions, e := p.Versions()
	if e != nil {
		t.Fatal(e)
	}
	return &nexttrust.CandidateStreamedStagedInput{Binding: binding, Record: r, Changes: c, Manifest: m, Versions: versions}
}

func TestCandidateStreamedOwnMemberFreshReopenActual(t *testing.T) {
	t.Parallel()
	st := newPublicPositionalSeriesMode(t, true)
	x := st.x
	ctx := t.Context()
	initial := &x.f.input.Initial
	reader, readerPair := scaleWriterAdmitOwnIdentity(t, st, 1, 203)
	writer, writerPair := scaleWriterAdmitOwnIdentity(t, st, 2, 204)
	x.f.budget.MaxChunks = 8
	x.f.budget.MaxMaterialBytes = 16 << 20
	x.f.budget.MaxPlanBytes = 20 << 20
	x.f.budget.Fixture.Material.MaxRequests = 8
	x.f.budget.Fixture.Material.MaxChunks = 8
	x.f.budget.Fixture.Material.MaxFetchedBytes = 16 << 20
	b := nexttrust.CandidateCreationBudget(x.f.budget)
	oci := nexttrust.CandidateOCIBudget{MaxRoots: 1, MaxManifestBytes: 1 << 20, MaxObjectsPerRoot: 128}
	selected, err := nexttrust.SelectCandidateExistingDevice(ctx, st.delta(t, x.host), initial, st.prior, writer.id, b.Fixture)
	if err != nil || selected == nil {
		t.Fatal(err)
	}
	position, err := st.prior.Value()
	if err != nil {
		t.Fatal(err)
	}
	promote := &nexttrust.CandidateScaleWriterPromotionInput{Expected: position, Target: *selected}
	promotion, err := nextrepo.PrepareCandidateScaleWriterPromotion(ctx, st.delta(t, x.host), initial, st.prior, promote, x.f.device.signer, x.f.budget)
	if err != nil || promotion == nil {
		t.Fatal(err)
	}
	delta, retained := ordinaryPlanReader(t, st, promotion, len(promotion.Bundles))
	auth, err := nexttrust.VerifyCandidatePublishedScaleWriterPromotion(ctx, delta, initial, st.prior, promote, &promotion.Cut, b.Fixture)
	if err != nil || auth == nil {
		t.Fatal(err)
	}
	st.prior = auth
	st.appendCut(t, promotion, retained)
	ws := &memberWriterCountingSigner{Signer: writer.signer}
	in := scaleMemberWriterAccess(t, st, writer, writerPair)
	oldA, oldB := bytes.Repeat([]byte{0x11}, 8193), bytes.Repeat([]byte{0x22}, 4099)
	in.Edits = []nexttrust.CandidateMemberEdit{memberWriterCreate("old synthetic A", oldA, true), memberWriterCreate("old synthetic B", oldB, true)}
	first, err := nextrepo.PrepareCandidateScaleMemberCommit(ctx, st.delta(t, x.host), in, ws, b)
	if err != nil || first == nil || len(first.Versions) != 2 {
		t.Fatal(err)
	}
	ordinarySource(t, st, []nexttrust.CandidateFixtureBundle{first.Bundle}, []nexttrust.CandidateFixtureLocator{first.Locator})
	in.Edits = nil
	in.Selected = []nexttrust.CandidateFixtureLocator{first.Locator}
	mixed := streamedMemberMixedEdits(first.Versions[0], first.Versions[1])
	b.Fixture.Material.MaxRequests = 4
	b.Fixture.Material.MaxChunks = 5
	b.Fixture.Material.MaxFetchedBytes = uint64(len(oldA)+len(oldB)) + mixed[0].Value.Size + mixed[2].Value.Size
	spool := &streamedCreateSpool{path: t.TempDir()}
	prep, err := nexttrust.PrepareCandidateScaleMemberStreamedEdits(ctx, st.delta(t, x.host), in, mixed, spool, ws, b, oci)
	if err != nil || prep == nil {
		t.Fatal(err)
	}
	staged := stagedStreamedInput(t, prep)
	// Discard authoring request/plan: fresh reconstruction uses only actual
	// detached signed/encrypted records, expected manifest, read-only store,
	// and a newly constructed accepted witness for the same own recipient.
	fresh := scaleMemberWriterAccess(t, st, writer, writerPair)
	fresh.Selected = slices.Clone(in.Selected)
	readStore := &streamedCreateSpool{path: spool.path}
	ro := &streamedReopenReadSpool{store: readStore}
	signs, writes := ws.calls, x.r.publicationCounts()
	pinBefore, err := st.store.Read(ctx)
	if err != nil || pinBefore == nil {
		t.Fatal(err)
	}
	reject := func(access *nexttrust.CandidateScaleMemberWriterInput, stage *nexttrust.CandidateStreamedStagedInput, budget nexttrust.CandidateCreationBudget) {
		t.Helper()
		got, err := nexttrust.ReopenCandidateScaleMemberStreamedEdits(ctx, st.delta(t, x.host), access, stage, ro, budget, oci)
		if got != nil || err == nil || readStore.puts != 0 || ws.calls != signs || x.r.publicationCounts() != writes {
			t.Fatal("invalid staged input returned or wrote", err)
		}
	}
	wrong := *fresh
	wrong.Expected.Scope[0] ^= 1
	reject(&wrong, staged, b)
	wrong = *fresh
	wrong.Identity = readerPair.Identity
	reject(&wrong, staged, b)
	readerAgain := scaleMemberWriterAccess(t, st, reader, readerPair)
	readerAgain.Selected = fresh.Selected
	reject(readerAgain, staged, b)
	wrong = *fresh
	wrong.Selected = nil
	reject(&wrong, staged, b)
	wrong = *fresh
	wrong.Selected = append(slices.Clone(fresh.Selected), first.Locator)
	reject(&wrong, staged, b)
	limited := b
	limited.Fixture.Material.MaxRequests--
	reject(fresh, staged, limited)
	limited = b
	limited.Fixture.Material.MaxChunks--
	reject(fresh, staged, limited)
	limited = b
	limited.Fixture.Material.MaxFetchedBytes--
	reject(fresh, staged, limited)
	for _, change := range []func(*nexttrust.CandidateStreamedStagedInput){
		func(v *nexttrust.CandidateStreamedStagedInput) { v.Record[0] ^= 1 },
		func(v *nexttrust.CandidateStreamedStagedInput) { v.Changes[0] ^= 1 },
		func(v *nexttrust.CandidateStreamedStagedInput) { v.Binding.Manifest[0] ^= 1 },
		func(v *nexttrust.CandidateStreamedStagedInput) { v.Binding.Locator.Owner.Object[0] ^= 1 },
		func(v *nexttrust.CandidateStreamedStagedInput) { v.Versions[0].Artifact[0] ^= 1 },
		func(v *nexttrust.CandidateStreamedStagedInput) {
			v.Versions[0], v.Versions[1] = v.Versions[1], v.Versions[0]
		},
	} {
		bad := *staged
		bad.Record = bytes.Clone(bad.Record)
		bad.Changes = bytes.Clone(bad.Changes)
		bad.Versions = slices.Clone(bad.Versions)
		change(&bad)
		reject(fresh, &bad, b)
	}
	// A manifest with the same semantic descriptor set but different
	// ordered physical bytes, and its freshly recomputed expected digest,
	// must still fail exact reconstruction from actual signed material.
	var m ocispec.Manifest
	if err = json.Unmarshal(staged.Manifest, &m); err != nil {
		t.Fatal(err)
	}
	m.Layers[2], m.Layers[3] = m.Layers[3], m.Layers[2]
	wrongManifest, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	bad := *staged
	bad.Manifest = wrongManifest
	bad.Binding.Manifest = nexttrust.CandidateOCIManifestID(sha256.Sum256(wrongManifest))
	reject(fresh, &bad, b)
	// Actual old root material missing in the separate loopback fixture.
	cmp := routeComparison{s: st}
	path := fmt.Sprintf("/v2/%s/blobs/%s", testDataRepo, digest.FromBytes(first.Bundle.Objects[2]))
	cmp.withDamagedRetainedObject(t, path, false, func() { reject(fresh, staged, b) })
	// Actual new spool object missing/corrupt: never accept prior proof.
	file := spool.file(spool.objects[len(spool.objects)-1])
	raw, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.Remove(file); err != nil {
		t.Fatal(err)
	}
	reject(fresh, staged, b)
	if err = os.WriteFile(file, raw[:len(raw)-1], 0o600); err != nil {
		t.Fatal(err)
	}
	reject(fresh, staged, b)
	if err = os.WriteFile(file, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	reads := readStore.reads
	getM, getB, _ := x.r.counts()
	reopened, err := nexttrust.ReopenCandidateScaleMemberStreamedEdits(ctx, st.delta(t, x.host), fresh, staged, ro, b, oci)
	if err != nil || reopened == nil || readStore.reads-reads != 3 || ws.calls != signs || readStore.puts != 0 || x.r.publicationCounts() != writes {
		t.Fatal("actual fresh signerless reopen", err)
	}
	got, err := reopened.Versions()
	if err != nil || !slices.Equal(got, staged.Versions) {
		t.Fatal("exact versions", err)
	}
	binding, manifest, err := reopened.Manifest()
	if err != nil || binding != staged.Binding || !bytes.Equal(manifest, staged.Manifest) {
		t.Fatal("exact physical manifest", err)
	}
	record, changes, err := reopened.Records()
	if err != nil || !bytes.Equal(record, staged.Record) || !bytes.Equal(changes, staged.Changes) {
		t.Fatal("exact immutable prefix", err)
	}
	pinAfter, err := st.store.Read(ctx)
	if err != nil || pinAfter == nil || *pinAfter != *pinBefore {
		t.Fatal("pin changed")
	}
	m1, b1, _ := x.r.counts()
	t.Logf("actual fresh signerless mixed stage GET%d/%d, local independent reads%d, zero signer and writes", m1-getM, b1-getB, readStore.reads-reads)
	// Reopened result is detached from supplied expected bytes and
	// caller-facing copies.
	originalRecord := bytes.Clone(staged.Record)
	staged.Record[0] ^= 1
	again, _, err := reopened.Records()
	if err != nil || !bytes.Equal(again, originalRecord) {
		t.Fatal("staged input alias escaped", err)
	}
	staged.Record = originalRecord

	// Fresh delete-only uses an actual signed tombstone and exact prefix,
	// with zero new material budget and no read-only spool accesses.
	del := []nexttrust.CandidateStreamedMemberEdit{{Kind: nexttrust.CandidateMemberDelete, Artifact: first.Versions[1].Artifact, Observed: []nextwire.VersionID{first.Versions[1]}}}
	dBudget := b
	dBudget.MaxChunks = 0
	dBudget.MaxMaterialBytes = 0
	dBudget.Fixture.Material.MaxRequests = 1
	dBudget.Fixture.Material.MaxChunks = 1
	dBudget.Fixture.Material.MaxFetchedBytes = uint64(len(oldB))
	ds := &streamedCreateSpool{path: t.TempDir()}
	dp, err := nexttrust.PrepareCandidateScaleMemberStreamedEdits(ctx, st.delta(t, x.host), fresh, del, ds, ws, dBudget, oci)
	if err != nil || dp == nil {
		t.Fatal(err)
	}
	dsInput := stagedStreamedInput(t, dp)
	signs = ws.calls
	rd := &streamedCreateSpool{path: ds.path}
	reopenedDelete, err := nexttrust.ReopenCandidateScaleMemberStreamedEdits(ctx, st.delta(t, x.host), fresh, dsInput, &streamedReopenReadSpool{store: rd}, dBudget, oci)
	if err != nil || reopenedDelete == nil || rd.reads != 0 || rd.puts != 0 || ws.calls != signs || x.r.publicationCounts() != writes {
		t.Fatal("fresh delete-only reopen", err)
	}
	t.Log("fresh delete-only independently verified prior base and exact signed tombstone without new material read")
	// Independently advance accepted Anchor in the existing *test-only*
	// buffered fixture. An exact newer accepted witness cannot reopen
	// the previous staged direct Commit as current, even with same member.
	locs := []nexttrust.CandidateFixtureLocator{first.Locator}
	cut, err := nextrepo.PrepareCandidateScaleOrdinaryCut(ctx, st.delta(t, x.host), initial, st.prior, locs, x.f.device.signer, x.f.budget)
	if err != nil || cut == nil {
		t.Fatal(err)
	}
	ordinaryVerify(t, st, cut, locs)
	advanced := scaleMemberWriterAccess(t, st, writer, writerPair)
	afterWrites := x.r.publicationCounts()
	beforeRead := readStore.reads
	if got, e := nexttrust.ReopenCandidateScaleMemberStreamedEdits(ctx, st.delta(t, x.host), advanced, staged, ro, b, oci); got != nil || e == nil || ws.calls != signs || x.r.publicationCounts() != afterWrites || readStore.reads != beforeRead {
		t.Fatal("old stage accepted at actual newer Anchor", e)
	}

}
