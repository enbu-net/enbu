package nexttrust_test

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"testing"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/nextpinlocal"
	"github.com/enbu-net/enbu/pkg/artifact/nexttrust"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
)

func TestHistoricalLateSourceFullMaterialAndCreationHorizon(t *testing.T) {
	t.Parallel()
	st := newPublicPositionalSeries(t)
	x := st.x
	initial := &x.f.input.Initial
	genesis := initial.Anchor.Owner
	b := x.f.budget.Fixture
	view := makeHistoricalLateFixtureView(t, st)
	blob := make([]byte, int(nextwire.MaterialChunkBytes)+17)
	for i := range blob {
		blob[i] = byte(i % 251)
	}
	reqs := []nexttrust.CandidateCreationInput{
		{Metadata: nextwire.Metadata{Name: "synthetic inline creation", MediaType: "text/plain", Merge: nextwire.MergeOpaque, Tags: []string{}, Annotations: map[string]string{}}, Data: []byte("synthetic inline value")},
		{Metadata: nextwire.Metadata{Name: "synthetic binary creation", MediaType: "application/octet-stream", Merge: nextwire.MergeOpaque, Tags: []string{}, Annotations: map[string]string{}}, Data: blob, Blob: true},
	}
	total := uint64(len(reqs[0].Data) + len(blob))
	writes := x.r.publicationCounts()
	plans, e := nexttrust.PrepareHistoricalMaterialFixturesForTest(t.Context(), view.source, view.witness, initial, st.prior, x.f.device.signer, reqs, nexttrust.CandidateCreationBudget(x.f.budget))
	if e != nil || len(plans) != 5 || x.r.publicationCounts() != writes {
		t.Fatal("withheld multi-edit fixture", e)
	}
	var bundles []nexttrust.CandidateFixtureBundle
	var locs []nexttrust.CandidateFixtureLocator
	for _, p := range plans {
		bundles = append(bundles, p.Bundle)
		locs = append(locs, p.Locator)
	}
	good := plans[0]
	if good.Kind != nexttrust.HistoricalMaterialGoodForTest || len(good.Versions) != 2 || len(good.Bundle.Objects) != 4 {
		t.Fatal("multi-edit fixture shape")
	}
	plan1 := st.step(t, st.newJoin(t, 1))
	// Genuine signed sources are withheld until the first actual cut.
	pub, e := x.pub.Publish(t.Context(), bundles, locs, st.budget)
	if e != nil || pub == nil {
		t.Fatal(e)
	}
	st.bindings = append(st.bindings, pub.Bindings...)
	view = makeHistoricalLateFixtureView(t, st)
	covers := []nexttrust.CandidateFixtureLocator{plan1.Cut.Coverage}
	observe := func(loc nexttrust.CandidateFixtureLocator, budget nexttrust.CandidateFixtureBudget, maxPlain uint64) (*nexttrust.HistoricalSourceMaterialObservationForTest, error) {
		t.Helper()
		old, e := st.store.Read(t.Context())
		if e != nil {
			t.Fatal(e)
		}
		writes := x.r.publicationCounts()
		out, err := nexttrust.ObserveHistoricalSourceMaterialForTest(t.Context(), view.source, view.witness, initial, st.prior, genesis, loc, budget, maxPlain)
		after, e := st.store.Read(t.Context())
		if e != nil || after == nil || *after != *old || x.r.publicationCounts() != writes {
			t.Fatal("observation changed pin/provider", e)
		}
		if _, e = st.store.ReadIssuance(t.Context()); !errors.Is(e, nextpinlocal.ErrNoCandidateIssuance) {
			t.Fatal(e)
		}
		return out, err
	}
	check := func(wantCreation nexttrust.HistoricalCreationStateForTest) {
		t.Helper()
		m0, b0, _ := x.r.counts()
		out, e := observe(good.Locator, b, total)
		if e != nil || out == nil || len(out.Edits) != 2 || out.Tombstones != 0 || out.VerifiedBytes != total || out.FetchedChunks != 2 {
			t.Fatal("whole source material verification", out, e)
		}
		for i, row := range out.Edits {
			meta, e := artifact.EncodeBounded(&reqs[i].Metadata, b.Payload.MaxBytes)
			if e != nil {
				t.Fatal(e)
			}
			if row.Version != good.Versions[i] || row.Material == nil || row.Material.Mode != nexttrust.CandidateMaterialFull || row.Material.VerifiedBytes != uint64(len(reqs[i].Data)) || row.Material.Digest != nextwire.Digest(sha256.Sum256(reqs[i].Data)) || row.MetadataDigest != nextwire.Digest(sha256.Sum256(meta)) || row.Creation != wantCreation || row.CurrentCandidatePresent || row.CurrentLiveValue {
				t.Fatal("source material/creation identity", i, row)
			}
			clear(meta)
		}
		m1, b1, _ := x.r.counts()
		t.Logf("full source two values verified=%dB external chunks=%d creation-state=%d current absent; GET %d/%d", out.VerifiedBytes, out.FetchedChunks, wantCreation, m1-m0, b1-b0)
	}
	sourceState, e := nexttrust.ObserveHistoricalLateSourceForTest(t.Context(), view.source, view.witness, initial, st.prior, genesis, good.Locator, covers, b)
	if e != nil || sourceState == nil || !sourceState.SourceAuthenticated || sourceState.Coverage != nexttrust.HistoricalLateUnlistedKnownWindowForTest {
		t.Fatal(sourceState, e)
	}
	check(nexttrust.HistoricalCreationAnchorInWindowForTest)
	conditions := func(loc nexttrust.CandidateFixtureLocator, maxPlain uint64) (*nexttrust.HistoricalCreationConditionsForTest, error) {
		t.Helper()
		before := x.r.publicationCounts()
		old, e := st.store.Read(t.Context())
		if e != nil {
			t.Fatal(e)
		}
		out, err := nexttrust.ObserveHistoricalDirectCreationConditionsForTest(t.Context(), view.source, view.witness, initial, st.prior, genesis, loc, covers, b, maxPlain)
		after, e := st.store.Read(t.Context())
		if e != nil || after == nil || *after != *old || before != x.r.publicationCounts() {
			t.Fatal("condition observation wrote", e)
		}
		return out, err
	}
	assertConditional := func() {
		t.Helper()
		out, e := conditions(good.Locator, total)
		if e != nil || out == nil || out.Disposition != nexttrust.HistoricalCreationConditionalKnownPinForTest || out.Source == nil || out.Source.Coverage != nexttrust.HistoricalLateUnlistedKnownWindowForTest || out.Material == nil || out.Material.VerifiedBytes != total {
			t.Fatal("conditional known-pin creation", out, e)
		}
	}
	assertConditional()
	// The previously covered creation is present in actual current
	// Snapshot. Presence is not a claim about arbitrary observed base.
	existing, e := observe(x.f.creation.Locator, b, uint64(len(x.f.data)))
	if e != nil || existing == nil || len(existing.Edits) != 1 || !existing.Edits[0].CurrentCandidatePresent || !existing.Edits[0].CurrentLiveValue {
		t.Fatal("current live presence", existing, e)
	}
	// All four material-only variants are actual signed, AEAD-authenticated
	// source Changes under the old writer, but no partial material proof.
	for _, p := range plans[1:] {
		state, e := nexttrust.ObserveHistoricalLateSourceForTest(t.Context(), view.source, view.witness, initial, st.prior, genesis, p.Locator, covers, b)
		if e != nil || state == nil || !state.SourceAuthenticated || state.Coverage != nexttrust.HistoricalLateUnlistedKnownWindowForTest {
			t.Fatal("variant should have valid source", p.Kind, state, e)
		}
		out, e := observe(p.Locator, b, total)
		if e == nil || out != nil {
			t.Fatal("invalid material accepted or partial output", p.Kind, e)
		}
		if p.Kind == nexttrust.HistoricalMaterialWrongDigestForTest && !errors.Is(e, nexttrust.ErrCandidateMaterialDigest) {
			t.Fatal("wrong full digest not reached", e)
		}
	}
	// The second external chunk is missing after the inline and first
	// blob chunk were available; nothing partial can be returned.
	last := sha256.Sum256(good.Bundle.Objects[3])
	path := "/v2/" + testDataRepo + "/blobs/sha256:" + hex.EncodeToString(last[:])
	cmp := routeComparison{s: st}
	cmp.withDamagedRetainedObject(t, path, false, func() {
		x.r.mu.Lock()
		beforeBytes := x.r.blobBytes
		x.r.mu.Unlock()
		if v, e := observe(good.Locator, b, total); v != nil || e == nil {
			t.Fatal("missing second chunk partial result", e)
		}
		x.r.mu.Lock()
		fetched := x.r.blobBytes - beforeBytes
		x.r.mu.Unlock()
		if fetched < len(good.Bundle.Objects[2]) {
			t.Fatal("failure did not reach first full external chunk", fetched)
		}
		t.Logf("missing second chunk after first full chunk served (%d provider blob bytes), no partial observation", fetched)
	})
	for _, bad := range []nexttrust.CandidateFixtureMaterialBudget{
		{MaxRequests: 1, MaxChunks: 4, MaxFetchedBytes: 32 << 20, MaxPackBytes: b.Material.MaxPackBytes},
		{MaxRequests: 2, MaxChunks: 1, MaxFetchedBytes: 32 << 20, MaxPackBytes: b.Material.MaxPackBytes},
		{MaxRequests: 2, MaxChunks: 4, MaxFetchedBytes: uint64(len(blob)) - 1, MaxPackBytes: b.Material.MaxPackBytes},
	} {
		small := b
		small.Material = bad
		if v, e := observe(good.Locator, small, total); v != nil || !errors.Is(e, nextwire.ErrPayloadBudget) {
			t.Fatal("whole proof budget accepted", e)
		}
	}
	if v, e := observe(good.Locator, b, total-1); v != nil || !errors.Is(e, nextwire.ErrPayloadBudget) {
		t.Fatal("total plaintext budget accepted", e)
	}
	tiny := b
	tiny.Material.MaxPackBytes = 128
	if v, e := observe(good.Locator, tiny, total); v != nil || e == nil {
		t.Fatal("pack budget accepted", e)
	}
	snapPath := historicalFixtureManifestPath(t, st.bindings, plan1.Cut.Snapshot)
	cmp.withDamagedRetainedObject(t, snapPath, false, func() {
		if v, e := observe(good.Locator, b, total); v != nil || e == nil {
			t.Fatal("missing actual current Snapshot accepted", e)
		}
	})
	oldSnapPath := historicalFixtureManifestPath(t, st.bindings, initial.Snapshot)
	oldSnapID := sha256.Sum256(x.f.bundles[3].Objects[0])
	oldSnapBlob := "/v2/" + testDataRepo + "/blobs/sha256:" + hex.EncodeToString(oldSnapID[:])
	cmp.withDamagedRetainedObject(t, oldSnapPath, false, func() {
		cmp.withDamagedRetainedObject(t, oldSnapBlob, false, func() { check(nexttrust.HistoricalCreationAnchorInWindowForTest) })
	})
	plan2 := st.step(t, st.newJoin(t, 2))
	covers = append(covers, plan2.Cut.Coverage)
	view = makeHistoricalLateFixtureView(t, st)
	state, e := nexttrust.ObserveHistoricalLateSourceForTest(t.Context(), view.source, view.witness, initial, st.prior, genesis, good.Locator, covers, b)
	if e != nil || state == nil || state.Coverage != nexttrust.HistoricalLateUnlistedKnownWindowForTest || state.CheckedCuts != 2 {
		t.Fatal("coverage boundary", state, e)
	}
	// The source is exactly the predecessor of horizon; the CDDL
	// rule permits this boundary if the actual successor status and
	// independent conditions verify. Still not actual import approval.
	check(nexttrust.HistoricalCreationSuccessorAtHorizonForTest)
	assertConditional()
	t.Log("source creation predecessor-of-horizon + fully authenticated known unlisted window/continuous writer/full material/no base: conditional known-pin observation")
	// Covered sources never reapply, even with no material budget.
	done, e := conditions(x.f.creation.Locator, 0)
	if e != nil || done == nil || done.Disposition != nexttrust.HistoricalCreationAlreadySettledForTest || done.Material != nil {
		t.Fatal("covered source no-op", done, e)
	}
	requiredCoverage := historicalFixtureManifestPath(t, st.bindings, plan1.Cut.Coverage)
	cmp.withDamagedRetainedObject(t, requiredCoverage, false, func() {
		unknown, e := conditions(good.Locator, total)
		if e == nil || unknown == nil || unknown.Disposition != nexttrust.HistoricalCreationUnknownRetryForTest || unknown.Material != nil {
			t.Fatal("missing boundary Coverage did not stay unknown", unknown, e)
		}
	})
	plan3 := st.step(t, st.newJoin(t, 3))
	covers = append(covers, plan3.Cut.Coverage)
	view = makeHistoricalLateFixtureView(t, st)
	// Now the source's successor itself is before horizon. Full old
	// bytes still verify, but status is Unknown and the creation
	// observation requires original-author review, not reapplication.
	check(nexttrust.HistoricalCreationBehindHorizonReviewForTest)
	review, e := conditions(good.Locator, total)
	if e != nil || review == nil || review.Disposition != nexttrust.HistoricalCreationAuthorReviewForTest || review.Source == nil || review.Source.Coverage != nexttrust.HistoricalLateUnknownForTest || review.Material != nil {
		t.Fatal("older creation review", review, e)
	}
	t.Log("older source review, covered no-op and missing boundary Coverage Unknown; no import or approval")
}
