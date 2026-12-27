//go:build fixture

package nexttrust_test

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"fmt"
	"slices"
	"testing"

	"github.com/enbu-net/enbu/pkg/artifact/nextmemberflow"
	"github.com/enbu-net/enbu/pkg/artifact/nextmemberlocal"
	"github.com/enbu-net/enbu/pkg/artifact/nextpinlocal"
	"github.com/enbu-net/enbu/pkg/artifact/nextrepo"
	"github.com/enbu-net/enbu/pkg/artifact/nexttrust"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
)

type actualStreamedCutSource struct {
	dir   string
	input *actualCompletionInput
	packs [][]byte
}

// Real service publication, fresh independently verified remote binding,
// and marker. No member bundle fixture injection or republishing.
func publishActualStreamedCutSource(t *testing.T, st *publicPositionalSeries, in *nexttrust.CandidateScaleMemberWriterInput, selected []nexttrust.CandidateFixtureLocator, edits []nexttrust.CandidateStreamedMemberEdit, signer *memberWriterCountingSigner, b nexttrust.CandidateCreationBudget) *actualStreamedCutSource {
	t.Helper()
	dir := t.TempDir()
	svc, store := openActualStreamService(t, st, dir, b, streamedStoreBudget())
	defer func() { _ = store.Close() }()
	signs, writes := signer.calls, st.x.r.publicationCounts()
	m0, b0, _ := st.x.r.counts()
	out, e := svc.Begin(t.Context(), &nextmemberflow.StreamBeginRequest{Scope: streamServiceContext(st, in), Selected: selected, Edits: edits}, signer)
	assertStreamServiceState(t, out, e, nextmemberflow.StreamPublishedPendingRetained, false)
	m1, b1, _ := st.x.r.counts()
	published := st.x.r.publicationCounts()
	if signer.calls != signs+2 || published.manifestPuts-writes.manifestPuts != 1 || published.accepted-writes.accepted != 1 {
		t.Fatal("actual member immutable publication counts", writes, published, signer.calls)
	}
	t.Logf("actual streamed member root edits%d GET%d/%d HEAD%d POST%d blobPUT%d manifestPUT%d own-sign2", len(edits), m1-m0, b1-b0, published.heads-writes.heads, published.posts-writes.posts, published.blobPuts-writes.blobPuts, published.manifestPuts-writes.manifestPuts)
	expected := readActualServiceIntent(t, st, store, in, b)
	if out.Locator != expected.binding.Locator || len(expected.versions) != len(edits) {
		t.Fatal("actual publication locator/versions", out.Locator)
	}
	packs := readAllMarkerPacks(t, store, expected.materials)
	// The returned binding which enters the authority's known source
	// map comes from actual fresh remote-only immutable verification.
	r := completionRemote(t, st)
	completed, e := nexttrust.RecoverPublishedCandidateStreamedCompletion(t.Context(), r, st.delta(t, st.x.host), in, expected.wire, b, st.budget.Roots, 1<<20)
	assertRemoteCompletion(t, completed, e, expected)
	binding, e := completed.Binding()
	if e != nil || binding != expected.binding || r.manifests.Load() != 1 || st.x.r.publicationCounts() != published {
		t.Fatal("exact remote binding", e)
	}
	// Mark under fresh prior accepted role, before adding this new root
	// to subsequent callers' known route map. No local deletion.
	completion, reads := markerActualContext(t, st, in, b)
	e = store.Run(t.Context(), func(s *nextmemberlocal.StreamSession) error { return s.MarkCompletionWitness(t.Context(), completion) })
	if e != nil || reads.manifests.Load() != 1 || st.x.r.publicationCounts() != published || signer.calls != signs+2 {
		t.Fatal("actual rooted marker", e)
	}
	checkActualMarkedState(t, store, expected.wire)
	assertMarkerPacks(t, store, expected.materials, packs)
	st.bindings = append(st.bindings, binding)
	return &actualStreamedCutSource{dir: dir, input: expected, packs: packs}
}

func checkStreamedCutHistory(t *testing.T, observed *nexttrust.OrdinaryScalePageForTest, writer nextwire.DeviceID, first, second *actualCompletionInput) {
	t.Helper()
	wantGroups := map[nextwire.StatementID][]nexttrust.MultiScaleHistoryEditForTest{
		first.binding.Locator.Owner.Statement:  {{Artifact: first.versions[0].Artifact, Operation: "set"}, {Artifact: first.versions[1].Artifact, Operation: "set"}},
		second.binding.Locator.Owner.Statement: {{Artifact: second.versions[0].Artifact, Operation: "set"}, {Artifact: second.versions[1].Artifact, Operation: "delete"}, {Artifact: second.versions[2].Artifact, Operation: "set"}},
	}
	if len(observed.GroupDetails) != len(wantGroups) {
		t.Fatal("actual grouped history")
	}
	for id, g := range observed.GroupDetails {
		if g.Author != writer || g.Commit != id || g.EditCount != uint64(len(wantGroups[id])) || !slices.Equal(g.Edits, wantGroups[id]) {
			t.Fatal("actual original writer/ordered edits", g)
		}
	}
}

func verifyStreamedCutRecipient(t *testing.T, st *publicPositionalSeries, observed *nexttrust.OrdinaryScalePageForTest, in *nexttrust.CandidateScaleMemberWriterInput, want []nextwire.VersionID, values [][]byte, b nexttrust.CandidateCreationBudget) {
	t.Helper()
	public := st.x.f.input.Initial
	public.Identity = nil // independent own recipient only
	view := makeHistoricalLateFixtureView(t, st)
	m0, b0, _ := st.x.r.counts()
	recipient, e := nexttrust.InspectOrdinaryScaleRecipientForTest(t.Context(), view.source, &public, st.prior, in.Device, in.Identity, want, b.Fixture)
	m1, b1, _ := st.x.r.counts()
	if e != nil || recipient == nil || !slices.Equal(recipient.Live, observed.Live) || !slices.Equal(recipient.Tombstones, observed.Tombstones) || len(recipient.Material) != len(values) || recipient.HistorySameAudienceGroups != 2 {
		t.Fatal("independent recipient actual projection", e)
	}
	for i, m := range recipient.Material {
		if m.Version != want[i] || m.VerifiedBytes != uint64(len(values[i])) || m.Digest != nextwire.Digest(sha256.Sum256(values[i])) {
			t.Fatal("independent recipient material", i)
		}
	}
	t.Logf("actual separate recipient after streamed Cut GET%d/%d, live%d tombstones%d exact material%d", m1-m0, b1-b0, len(recipient.Live), len(recipient.Tombstones), len(recipient.Material))
}

func checkStreamedMarkerAfterCut(t *testing.T, st *publicPositionalSeries, stage *actualStreamedCutSource, current *nexttrust.CandidateScaleMemberWriterInput, b nexttrust.CandidateCreationBudget, signer *memberWriterCountingSigner) {
	t.Helper()
	writes, signs := st.x.r.publicationCounts(), signer.calls
	svc, store := openActualStreamService(t, st, stage.dir, b, streamedStoreBudget())
	defer func() { _ = store.Close() }()
	// New signed current accepted position cannot serve as historical
	// original intent completion; no prospective remote request.
	completion, reads := markerActualContext(t, st, current, b)
	e := store.Run(t.Context(), func(s *nextmemberlocal.StreamSession) error { return s.MarkCompletionWitness(t.Context(), completion) })
	if !errors.Is(e, nexttrust.ErrCandidatePinIdentity) || reads.manifests.Load() != 0 || reads.blobs.Load() != 0 {
		t.Fatal("stale marker promoted from new position", e, reads.manifests.Load())
	}
	out, e := svc.Resume(t.Context(), streamServiceContext(st, current))
	assertStreamServiceState(t, out, e, nextmemberflow.StreamReviewRequired, true)
	v := stage.input.versions[0]
	out, e = svc.Begin(t.Context(), &nextmemberflow.StreamBeginRequest{Scope: streamServiceContext(st, current), Edits: []nexttrust.CandidateStreamedMemberEdit{{Kind: nexttrust.CandidateMemberDelete, Artifact: v.Artifact, Observed: []nextwire.VersionID{v}}}}, signer)
	assertStreamServiceState(t, out, e, nextmemberflow.StreamReviewRequired, true)
	checkActualMarkedState(t, store, stage.input.wire)
	assertMarkerPacks(t, store, stage.input.materials, stage.packs)
	if st.x.r.publicationCounts() != writes || signer.calls != signs {
		t.Fatal("stale marker allowed signing or publication")
	}
}

func TestCandidateActualStreamedServiceRootsOrdinaryAuthorityCut(t *testing.T) {
	t.Parallel()
	st := newPublicPositionalSeriesMode(t, true)
	x := st.x
	ctx := t.Context()
	initial := &x.f.input.Initial
	reader, readerPair := scaleWriterAdmitOwnIdentity(t, st, 1, 203)
	writer, writerPair := scaleWriterAdmitOwnIdentity(t, st, 2, 204)
	// Explicit synthetic workload budget only. Existing production
	// defaults and protocol limits are not changed.
	x.f.budget.MaxChunks = 16
	x.f.budget.MaxMaterialBytes = 32 << 20
	x.f.budget.MaxPlanBytes = 40 << 20
	x.f.budget.Fixture.Material.MaxRequests = 12
	x.f.budget.Fixture.Material.MaxChunks = 16
	x.f.budget.Fixture.Material.MaxFetchedBytes = 32 << 20
	b := nexttrust.CandidateCreationBudget(x.f.budget)
	beforePromotion := scaleMemberWriterAccess(t, st, writer, writerPair)
	chosen, e := nexttrust.SelectCandidateExistingDevice(ctx, st.delta(t, x.host), initial, st.prior, writer.id, b.Fixture)
	if e != nil || chosen == nil {
		t.Fatal(e)
	}
	promote := &nexttrust.CandidateScaleWriterPromotionInput{Expected: beforePromotion.Expected, Target: *chosen}
	promotion, e := nextrepo.PrepareCandidateScaleWriterPromotion(ctx, st.delta(t, x.host), initial, st.prior, promote, x.f.device.signer, x.f.budget)
	if e != nil || promotion == nil {
		t.Fatal(e)
	}
	delta, retained := ordinaryPlanReader(t, st, promotion, len(promotion.Bundles))
	auth, e := nexttrust.VerifyCandidatePublishedScaleWriterPromotion(ctx, delta, initial, st.prior, promote, &promotion.Cut, b.Fixture)
	if e != nil || auth == nil {
		t.Fatal(e)
	}
	st.prior = auth
	st.appendCut(t, promotion, retained)
	access := func() *nexttrust.CandidateScaleMemberWriterInput {
		return scaleMemberWriterAccess(t, st, writer, writerPair)
	}
	old := access()
	ws := &memberWriterCountingSigner{Signer: writer.signer}
	pinBefore, e := st.store.Read(ctx)
	if e != nil || pinBefore == nil {
		t.Fatal(e)
	}

	oldA := bytes.Repeat([]byte{0x11}, int(nextwire.MaterialChunkBytes)+31)
	retainedB := bytes.Repeat([]byte{0x22}, 8193)
	firstEdits := append(streamServiceCreate(oldA, uint64(len(oldA))), streamServiceCreate(retainedB, uint64(len(retainedB)))...)
	first := publishActualStreamedCutSource(t, st, access(), nil, firstEdits, ws, b)
	if len(first.packs) != 3 || len(first.input.versions) != 2 {
		t.Fatal("first actual streamed root")
	}
	// Replace the initial live value, delete first's first created
	// artifact, and create another binary. This requires the actual
	// selected first immutable service root; retains first's second.
	secondEdits := streamedMemberMixedEdits(x.f.creation.Version, first.input.versions[0])
	second := publishActualStreamedCutSource(t, st, access(), []nexttrust.CandidateFixtureLocator{first.input.binding.Locator}, secondEdits, ws, b)
	if len(second.packs) != 3 || len(second.input.versions) != 3 || ws.calls != 4 {
		t.Fatal("mixed actual second streamed root")
	}
	// Independent valid but unselected source is a real negative for
	// Coverage membership, not a malformed local intent.
	omittedSigner := &memberWriterCountingSigner{Signer: writer.signer}
	omitted := publishActualStreamedCutSource(t, st, access(), nil, streamServiceCreate([]byte{0x51}, 1), omittedSigner, b)
	oldReader := st.delta(t, x.host)
	locs := []nexttrust.CandidateFixtureLocator{second.input.binding.Locator, first.input.binding.Locator}
	writes := x.r.publicationCounts()
	authoritySigner := &memberWriterCountingSigner{Signer: x.f.device.signer}
	reject := func(l []nexttrust.CandidateFixtureLocator, budget nexttrust.CandidateFirstCutBudget) {
		t.Helper()
		plan, e := nextrepo.PrepareCandidateScaleOrdinaryCut(ctx, st.delta(t, x.host), initial, st.prior, l, authoritySigner, budget)
		if e == nil || plan != nil || authoritySigner.calls != 0 || x.r.publicationCounts() != writes {
			t.Fatal("invalid ordinary Cut staged/signed", e)
		}
	}
	reject(locs[:1], x.f.budget)
	reject(append(slices.Clone(locs), locs[0]), x.f.budget)
	limited := x.f.budget
	limited.Fixture.Replay.MaxCommits = 1
	reject(locs, limited)
	cmp := routeComparison{s: st}
	path := historicalFixtureManifestPath(t, st.bindings, second.input.binding.Locator)
	for _, corrupt := range []bool{false, true} {
		cmp.withDamagedRetainedObject(t, path, corrupt, func() { reject(locs, x.f.budget) })
	}
	path = fmt.Sprintf("/v2/%s/blobs/%s", testDataRepo, second.input.shape.Materials[0].Descriptor.Digest)
	for _, corrupt := range []bool{false, true} {
		cmp.withDamagedRetainedObject(t, path, corrupt, func() { reject(locs, x.f.budget) })
	}
	m0, b0, _ := x.r.counts()
	cut, e := nextrepo.PrepareCandidateScaleOrdinaryCut(ctx, st.delta(t, x.host), initial, st.prior, locs, authoritySigner, x.f.budget)
	m1, b1, _ := x.r.counts()
	if e != nil || cut == nil || authoritySigner.calls != 1 || x.r.publicationCounts() != writes {
		t.Fatal("actual authority from only published member roots", e)
	}
	if len(cut.Bundles) != 3 || len(cut.Bundles[0].Objects) != 1 {
		t.Fatal("ordinary control shape")
	}
	t.Logf("actual authority Cut prepare selected two service roots GET%d/%d authority-sign1 zero writes", m1-m0, b1-b0)
	ordinaryCheckCiphertext(t, cut, append([][]byte{first.packs[2]}, second.packs...))

	// Publish ONLY actual new authority Anchor/Snapshot/Coverage.
	// Member roots are already remote and are never injected/reposted.
	cutLocs := []nexttrust.CandidateFixtureLocator{cut.Cut.Anchor, cut.Cut.Snapshot, cut.Cut.Coverage}
	receipt, e := x.pub.Publish(ctx, cut.Bundles, cutLocs, st.budget)
	if e != nil || receipt == nil || len(receipt.Bindings) != 3 {
		t.Fatal("actual authority publication", e)
	}
	pub := x.r.publicationCounts()
	if pub.manifestPuts-writes.manifestPuts != 3 || pub.accepted-writes.accepted != 3 {
		t.Fatal("unexpected member republish", pub, writes)
	}
	t.Logf("actual ordinary authority publication HEAD%d POST%d blobPUT%d manifestPUT%d", pub.heads-writes.heads, pub.posts-writes.posts, pub.blobPuts-writes.blobPuts, pub.manifestPuts-writes.manifestPuts)
	// Independent actual remote verified readback, no local pin commit.
	delta, retained = ordinaryPlanReader(t, st, cut, 0)
	m0, b0, _ = x.r.counts()
	pin, newAuthority, e := nexttrust.VerifyCandidatePublishedScaleOrdinaryCut(ctx, delta, initial, st.prior, locs, &cut.Cut, x.f.budget.Fixture)
	m1, b1, _ = x.r.counts()
	if e != nil || pin == nil || newAuthority == nil {
		t.Fatal("independent authority readback", e)
	}
	newPosition, e := newAuthority.Value()
	if e != nil || newPosition.Anchor != cut.Cut.Anchor.Owner || newPosition.Sequence != old.Expected.Sequence+1 {
		t.Fatal("ordinary exact next sequence/generation", e)
	}
	t.Logf("independent actual authority Cut readback GET%d/%d", m1-m0, b1-b0)
	st.prior = newAuthority
	beforeBindings := len(st.bindings)
	st.appendCut(t, cut, retained)
	if !slices.Equal(st.bindings[beforeBindings:], receipt.Bindings) {
		t.Fatal("actual authority root bindings mismatch")
	}
	want := []nextwire.VersionID{second.input.versions[0], first.input.versions[1], second.input.versions[2]}
	values := [][]byte{bytes.Repeat([]byte{0x53, 0x02, 0xff}, int(nextwire.MaterialChunkBytes/3)+1), retainedB, bytes.Repeat([]byte{0x72}, 8193)}
	observed := ordinaryInspect(t, st, want, values)
	if len(observed.Live) != 3 || len(observed.Tombstones) != 1 || observed.Tombstones[0] != second.input.versions[1] || observed.Groups != 2 || observed.Generation != 3 {
		t.Fatal("exact actual streamed Cut projection", observed)
	}
	ordinaryCheckSourceIDs(t, observed, locs, []uint64{3, 2})
	checkStreamedCutHistory(t, observed, writer.id, first.input, second.input)
	verifyStreamedCutRecipient(t, st, observed, scaleMemberWriterAccess(t, st, reader, readerPair), want, values, b)
	verifyStreamedCutRecipient(t, st, observed, access(), want, values, b)
	checkStreamedCoveredActual(t, st, oldReader, old, access(), first, second, omitted, &cut.Cut, b)
	// Original markers remain exact and review-blocked under NEW
	// accepted context. No stale privilege or local/remote deletion.
	checkStreamedMarkerAfterCut(t, st, first, access(), b, ws)
	checkStreamedMarkerAfterCut(t, st, second, access(), b, ws)
	checkStreamedMarkerAfterCut(t, st, omitted, access(), b, omittedSigner)
	pinAfter, e := st.store.Read(ctx)
	if e != nil || pinAfter == nil || pinAfter.Value != pinBefore.Value || pinAfter.LocalGeneration != pinBefore.LocalGeneration || x.r.publicationCounts() != pub || ws.calls != 4 || authoritySigner.calls != 1 {
		t.Fatal("unexpected pin or publication/signature mutation", e)
	}
	if _, e = st.store.ReadIssuance(ctx); !errors.Is(e, nextpinlocal.ErrNoCandidateIssuance) {
		t.Fatal("authority durable issuance changed", e)
	}
}

// Read-only covered observation must not turn an old marker into a
// write-capable or cleanup-capable state. Actual old source and new
// accepted recipient witnesses are independently read against loopback.
func checkStreamedCoveredActual(t *testing.T, st *publicPositionalSeries, oldReader *nexttrust.CandidateDeltaFixtureReader, old, current *nexttrust.CandidateScaleMemberWriterInput, first, second, omitted *actualStreamedCutSource, cut *nexttrust.CandidateFixtureCut, b nexttrust.CandidateCreationBudget) {
	t.Helper()
	currentReader := st.delta(t, st.x.host)
	writes := st.x.r.publicationCounts()
	ctx := t.Context()
	verify := func(stage *actualStreamedCutSource, states []nexttrust.CandidateStreamedCoveredVersionState) {
		t.Helper()
		r := completionRemote(t, st)
		m0, b0, _ := st.x.r.counts()
		observed, e := nexttrust.ObserveCandidateStreamedCoveredSuccessor(ctx, r, oldReader, currentReader, old, current, &cut.Coverage, stage.input.wire, b, b.Fixture, st.budget.Roots, 1<<20)
		m1, b1, _ := st.x.r.counts()
		if e != nil || observed == nil {
			t.Fatal("actual covered observation", e)
		}
		got, e := observed.Versions()
		if e != nil || len(got) != len(states) || r.manifests.Load() != 1 {
			t.Fatal("covered exact versions", e, got)
		}
		for i, state := range states {
			if got[i].Version != stage.input.versions[i] || got[i].State != state {
				t.Fatal("covered version disposition", i, got[i], state)
			}
		}
		got[0] = nexttrust.CandidateStreamedCoveredVersion{}
		again, e := observed.Versions()
		if e != nil || again[0].Version != stage.input.versions[0] {
			t.Fatal("observation aliases result", e)
		}
		t.Logf("read-only post-Cut covered observation versions%d GET%d/%d prospective%d/%d", len(states), m1-m0, b1-b0, r.manifests.Load(), r.blobs.Load())
	}
	verify(first, []nexttrust.CandidateStreamedCoveredVersionState{nexttrust.CandidateStreamedCoveredSuperseded, nexttrust.CandidateStreamedCoveredLive})
	verify(second, []nexttrust.CandidateStreamedCoveredVersionState{nexttrust.CandidateStreamedCoveredLive, nexttrust.CandidateStreamedCoveredTombstone, nexttrust.CandidateStreamedCoveredLive})
	reject := func(prior, now *nexttrust.CandidateScaleMemberWriterInput, cov *nexttrust.CandidateFixtureLocator, wire []byte, budget nexttrust.CandidateFixtureBudget, preflight bool) {
		t.Helper()
		r := completionRemote(t, st)
		out, e := nexttrust.ObserveCandidateStreamedCoveredSuccessor(ctx, r, oldReader, currentReader, prior, now, cov, wire, b, budget, st.budget.Roots, 1<<20)
		if out != nil || e == nil || preflight && (r.manifests.Load() != 0 || r.blobs.Load() != 0) {
			t.Fatal("unverified covered observation", e, r.manifests.Load(), r.blobs.Load())
		}
	}
	uncovered := completionRemote(t, st)
	absent, e := nexttrust.ObserveCandidateStreamedCoveredSuccessor(ctx, uncovered, oldReader, currentReader, old, current, &cut.Coverage, omitted.input.wire, b, b.Fixture, st.budget.Roots, 1<<20)
	if absent != nil || !errors.Is(e, nexttrust.ErrCandidateCoverageMismatch) || uncovered.manifests.Load() != 1 {
		t.Fatal("valid omitted actual root misclassified", e, uncovered.manifests.Load())
	}
	reject(old, old, &cut.Coverage, second.input.wire, b.Fixture, true)
	reject(current, current, &cut.Coverage, second.input.wire, b.Fixture, true)
	reject(old, current, &cut.Snapshot, second.input.wire, b.Fixture, true)
	mismatch := *current
	mismatch.Identity = st.x.f.input.Initial.Identity
	reject(old, &mismatch, &cut.Coverage, second.input.wire, b.Fixture, false)
	bad := bytes.Clone(second.input.wire)
	bad[len(bad)-1] ^= 1
	reject(old, current, &cut.Coverage, bad, b.Fixture, true)
	limited := b.Fixture
	limited.Material.MaxRequests = 1
	reject(old, current, &cut.Coverage, second.input.wire, limited, false)
	cmp := routeComparison{s: st}
	for _, loc := range []nexttrust.CandidateFixtureLocator{cut.Coverage, cut.Snapshot, second.input.binding.Locator} {
		path := historicalFixtureManifestPath(t, st.bindings, loc)
		for _, corrupt := range []bool{false, true} {
			cmp.withDamagedRetainedObject(t, path, corrupt, func() { reject(old, current, &cut.Coverage, second.input.wire, b.Fixture, false) })
		}
	}
	if st.x.r.publicationCounts() != writes {
		t.Fatal("covered observation wrote remote")
	}
}
