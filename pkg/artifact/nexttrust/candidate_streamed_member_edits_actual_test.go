//go:build fixture

package nexttrust_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"slices"
	"testing"

	"github.com/enbu-net/enbu/pkg/artifact/nextrepo"
	"github.com/enbu-net/enbu/pkg/artifact/nexttrust"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
	"github.com/opencontainers/go-digest"
	ocispec "github.com/opencontainers/image-spec/specs-go/v1"
)

func streamedMemberMixedEdits(first, second nextwire.VersionID) []nexttrust.CandidateStreamedMemberEdit {
	creates := streamedMemberCreates()
	return []nexttrust.CandidateStreamedMemberEdit{
		{Kind: nexttrust.CandidateMemberReplace, Artifact: first.Artifact, Observed: []nextwire.VersionID{first}, Value: &creates[0]},
		{Kind: nexttrust.CandidateMemberDelete, Artifact: second.Artifact, Observed: []nextwire.VersionID{second}},
		{Kind: nexttrust.CandidateMemberCreate, Value: &creates[1]},
	}
}
func streamedPreparedBundle(t *testing.T, p *nexttrust.CandidatePreparedStreamedEdits, spool *streamedCreateSpool, b nexttrust.CandidateCreationBudget, oci nexttrust.CandidateOCIBudget, count int) (nexttrust.CandidateFixtureBundle, nexttrust.CandidateFixtureLocator) {
	t.Helper()
	record, changes, err := p.Records()
	if err != nil {
		t.Fatal(err)
	}
	binding, manifest, err := p.Manifest()
	if err != nil {
		t.Fatal(err)
	}
	objects := [][]byte{record, changes}
	for _, id := range spool.objects {
		raw, err := spool.ReadMaterial(t.Context(), id, b.Fixture.MaxPackBytes)
		if err != nil {
			t.Fatal(err)
		}
		objects = append(objects, raw)
	}
	bundle := nexttrust.CandidateFixtureBundle{Role: nexttrust.CandidateFixtureCommitRoot, Owner: binding.Locator.Owner, Objects: objects}
	_, locs, err := nexttrust.BuildCandidateFixtureReader([]nexttrust.CandidateFixtureBundle{bundle}, nexttrust.CandidateFixtureReaderBudget{MaxRoots: 1, MaxObjects: b.MaxChunks + 2, MaxBytes: b.MaxPlanBytes})
	if err != nil || len(locs) != 1 || locs[0] != binding.Locator {
		t.Fatal("exact legacy locator", err)
	}
	enc, err := nexttrust.EncodeCandidateOCIFixtureRoot(&bundle, &locs[0], oci)
	if err != nil || enc.Binding != binding || !bytes.Equal(enc.ManifestBytes, manifest) {
		t.Fatal("exact legacy manifest", err)
	}
	var m ocispec.Manifest
	if err = json.Unmarshal(manifest, &m); err != nil || len(m.Layers) != count {
		t.Fatal("exact layer count", err)
	}
	return bundle, locs[0]
}

func TestCandidateStreamedOwnMemberMixedEditsActualPrepare(t *testing.T) {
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
	// Preexisting measured buffered root, seeded only in literal loopback
	// fixture using the old path. The streamed prepare never publishes.
	oldA, oldB := bytes.Repeat([]byte{0x11}, 8193), bytes.Repeat([]byte{0x22}, 4099)
	in.Edits = []nexttrust.CandidateMemberEdit{memberWriterCreate("old synthetic A", oldA, true), memberWriterCreate("old synthetic B", oldB, true)}
	first, err := nextrepo.PrepareCandidateScaleMemberCommit(ctx, st.delta(t, x.host), in, ws, b)
	if err != nil || first == nil || len(first.Versions) != 2 {
		t.Fatal(err)
	}
	ordinarySource(t, st, []nexttrust.CandidateFixtureBundle{first.Bundle}, []nexttrust.CandidateFixtureLocator{first.Locator})
	in.Edits = nil
	in.Selected = []nexttrust.CandidateFixtureLocator{first.Locator}
	old0, old1 := first.Versions[0], first.Versions[1]
	reject := func(access *nexttrust.CandidateScaleMemberWriterInput, edits []nexttrust.CandidateStreamedMemberEdit, budget nexttrust.CandidateCreationBudget) {
		t.Helper()
		spool := &streamedCreateSpool{path: t.TempDir()}
		signs, writes := ws.calls, x.r.publicationCounts()
		got, err := nexttrust.PrepareCandidateScaleMemberStreamedEdits(ctx, st.delta(t, x.host), access, edits, spool, ws, budget, oci)
		if got != nil || err == nil || spool.puts != 0 || ws.calls != signs || x.r.publicationCounts() != writes {
			t.Fatal("invalid edit staged, signed or returned", err)
		}
	}
	wrong := *in
	wrong.Selected = nil
	reject(&wrong, streamedMemberMixedEdits(old0, old1), b)
	wrongEdits := streamedMemberMixedEdits(old0, old1)
	wrongEdits[0].Observed[0].Commit[0] ^= 1
	reject(in, wrongEdits, b)
	duplicate := streamedMemberMixedEdits(old0, old0)
	reject(in, duplicate, b)
	wrongEdits = streamedMemberMixedEdits(old0, old1)
	wrongEdits[1].Value = wrongEdits[0].Value
	reject(in, wrongEdits, b)
	limited := b
	limited.Fixture.Material.MaxRequests = 3 // two bases plus two new values
	reject(in, streamedMemberMixedEdits(old0, old1), limited)
	limited = b
	limited.Fixture.Material.MaxChunks = 4 // two bases plus three new chunks
	reject(in, streamedMemberMixedEdits(old0, old1), limited)
	values := streamedMemberMixedEdits(old0, old1)
	fetched := uint64(len(oldA)+len(oldB)) + values[0].Value.Size + values[2].Value.Size
	limited = b
	limited.Fixture.Material.MaxFetchedBytes = fetched - 1
	reject(in, streamedMemberMixedEdits(old0, old1), limited)
	// Exact prior material must be fetched, not merely listed in selected root.
	cmp := routeComparison{s: st}
	chunkPath := fmt.Sprintf("/v2/%s/blobs/%s", testDataRepo, digest.FromBytes(first.Bundle.Objects[2]))
	cmp.withDamagedRetainedObject(t, chunkPath, false, func() { reject(in, streamedMemberMixedEdits(old0, old1), b) })
	// Real concurrent same-base replacements present in explicitly
	// selected current replay must not be silently reduced to one base.
	conflictLocs := []nexttrust.CandidateFixtureLocator{first.Locator}
	for _, data := range [][]byte{[]byte("conflict A"), []byte("conflict B")} {
		c := *in
		c.Edits = []nexttrust.CandidateMemberEdit{memberWriterReplace(old0, "synthetic conflict", data, false)}
		plan, e := nextrepo.PrepareCandidateScaleMemberCommit(ctx, st.delta(t, x.host), &c, ws, b)
		if e != nil || plan == nil {
			t.Fatal(e)
		}
		ordinarySource(t, st, []nexttrust.CandidateFixtureBundle{plan.Bundle}, []nexttrust.CandidateFixtureLocator{plan.Locator})
		conflictLocs = append(conflictLocs, plan.Locator)
	}
	conflicted := *in
	conflicted.Selected = conflictLocs
	reject(&conflicted, streamedMemberMixedEdits(old0, old1), b)
	// Real old material removed immediately after a valid own signature.
	postSpool := &streamedCreateSpool{path: t.TempDir()}
	x.r.mu.Lock()
	saved, ok := x.r.responses[chunkPath]
	x.r.mu.Unlock()
	if !ok {
		t.Fatal("prior fixture missing")
	}
	hook := &streamedCreateHookSigner{Signer: writer.signer, after: func() error { x.r.mu.Lock(); delete(x.r.responses, chunkPath); x.r.mu.Unlock(); return nil }}
	writes := x.r.publicationCounts()
	out, err := nexttrust.PrepareCandidateScaleMemberStreamedEdits(ctx, st.delta(t, x.host), in, streamedMemberMixedEdits(old0, old1), postSpool, hook, b, oci)
	x.r.mu.Lock()
	x.r.responses[chunkPath] = saved
	x.r.mu.Unlock()
	if out != nil || err == nil || hook.calls != 1 || x.r.publicationCounts() != writes {
		t.Fatal("post-sign old base missing accepted", err)
	}
	short := streamedMemberMixedEdits(old0, old1)
	short[2].Value.Reader = bytes.NewReader([]byte{1})
	shortSpool := &streamedCreateSpool{path: t.TempDir()}
	shortSigns := ws.calls
	if got, e := nexttrust.PrepareCandidateScaleMemberStreamedEdits(ctx, st.delta(t, x.host), in, short, shortSpool, ws, b, oci); got != nil || e == nil || ws.calls != shortSigns || shortSpool.puts < 2 || x.r.publicationCounts() != writes {
		t.Fatal("short later edit returned or signed", e)
	}
	// Delete-only has no fake material observation: exact two-prefix root.
	deletion := []nexttrust.CandidateStreamedMemberEdit{{Kind: nexttrust.CandidateMemberDelete, Artifact: old1.Artifact, Observed: []nextwire.VersionID{old1}}}
	deleteSpool := &streamedCreateSpool{path: t.TempDir()}
	dBudget := b
	dBudget.MaxChunks = 0
	dBudget.MaxMaterialBytes = 0
	signs := ws.calls
	deleted, err := nexttrust.PrepareCandidateScaleMemberStreamedEdits(ctx, st.delta(t, x.host), in, deletion, deleteSpool, ws, dBudget, oci)
	if err != nil || deleted == nil || deleteSpool.puts != 0 || deleteSpool.reads != 0 || ws.calls != signs+1 || x.r.publicationCounts() != writes {
		t.Fatal("delete-only preparation", err)
	}
	_, _ = streamedPreparedBundle(t, deleted, deleteSpool, dBudget, oci, 2)
	// Exact combined base/new budget success, no provider writes.
	exact := b
	exact.Fixture.Material.MaxRequests = 4
	exact.Fixture.Material.MaxChunks = 5
	exact.Fixture.Material.MaxFetchedBytes = fetched
	spool := &streamedCreateSpool{path: t.TempDir()}
	signs = ws.calls
	m0, b0, _ := x.r.counts()
	prepared, err := nexttrust.PrepareCandidateScaleMemberStreamedEdits(ctx, st.delta(t, x.host), in, streamedMemberMixedEdits(old0, old1), spool, ws, exact, oci)
	if err != nil || prepared == nil || ws.calls != signs+1 || x.r.publicationCounts() != writes || spool.puts != 3 || spool.reads != 9 {
		t.Fatal("mixed preparation", err)
	}
	versions, err := prepared.Versions()
	if err != nil || len(versions) != 3 || versions[0].Artifact != old0.Artifact || versions[1].Artifact != old1.Artifact || versions[2].Artifact == old0.Artifact || versions[2].Artifact == old1.Artifact {
		t.Fatal("exact ordered mixed versions", err)
	}
	m1, b1, _ := x.r.counts()
	t.Logf("actual mixed streamed edits: verified base+fresh GET%d/%d, local PUT%d/read%d, one signer no publication writes; delete-only two layers no spool", m1-m0, b1-b0, spool.puts, spool.reads)
	bundle, loc := streamedPreparedBundle(t, prepared, spool, b, oci, 5)
	// Test-only explicit buffered fixture seeding, not a streamed publisher.
	// Independent existing authority/recipient then verify produced edits.
	ordinarySource(t, st, []nexttrust.CandidateFixtureBundle{bundle}, []nexttrust.CandidateFixtureLocator{loc})
	locs := []nexttrust.CandidateFixtureLocator{first.Locator, loc}
	cut, err := nextrepo.PrepareCandidateScaleOrdinaryCut(ctx, st.delta(t, x.host), initial, st.prior, locs, x.f.device.signer, x.f.budget)
	if err != nil || cut == nil {
		t.Fatal("independent buffered verifier", err)
	}
	ordinaryVerify(t, st, cut, locs)
	want := []nextwire.VersionID{versions[0], versions[2]}
	expected := [][]byte{bytes.Repeat([]byte{0x53, 0x02, 0xff}, int(nextwire.MaterialChunkBytes/3)+1), bytes.Repeat([]byte{0x72}, 8193)}
	observed := ordinaryInspect(t, st, want, expected)
	if len(observed.Tombstones) != 1 || observed.Tombstones[0] != versions[1] || len(observed.Live) != 3 {
		t.Fatal("whole mixed replay/tombstone")
	}
	view := makeHistoricalLateFixtureView(t, st)
	public := *initial
	public.Identity = nil
	read, err := nexttrust.InspectOrdinaryScaleRecipientForTest(ctx, view.source, &public, st.prior, reader.id, readerPair.Identity, want, b.Fixture)
	if err != nil || read == nil || !slices.Equal(read.Live, observed.Live) || !slices.Equal(read.Tombstones, observed.Tombstones) || len(read.Material) != 2 {
		t.Fatal("separate actual recipient", err)
	}
	for i, got := range read.Material {
		if got.Version != want[i] || got.VerifiedBytes != uint64(len(expected[i])) || got.Digest != observed.Material[i].Digest {
			t.Fatal("separate actual recipient content")
		}
	}
}
