package nexttrust_test

import (
	"encoding/hex"
	"errors"
	"testing"

	"github.com/enbu-net/enbu/pkg/artifact/nextpinlocal"
	"github.com/enbu-net/enbu/pkg/artifact/nexttrust"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
	"github.com/opencontainers/go-digest"
)

func historicalFixtureManifestPath(t *testing.T, bindings []nexttrust.CandidateOCIRootBinding, loc nexttrust.CandidateFixtureLocator) string {
	t.Helper()
	for _, b := range bindings {
		if b.Locator == loc {
			return "/v2/" + fixtureOCIRepository(&loc) + "/manifests/sha256:" + hex.EncodeToString(b.Manifest[:])
		}
	}
	t.Fatal("exact manifest fixture missing")
	return ""
}
func TestHistoricalControlRoleAfterOldDataRootsUnavailable(t *testing.T) {
	t.Parallel()
	st := newPublicPositionalSeries(t)
	initial := &st.x.f.input.Initial
	b := st.x.f.budget.Fixture
	var first, selected, intermediate *nexttrust.CandidateCutPlan
	var selectedReceipt *nexttrust.CandidateScaleAuthorityReceipt
	var early, late nextwire.DeviceID
	for slot := uint64(1); slot <= 8; slot++ {
		in := st.newJoin(t, slot)
		plan := st.step(t, in)
		switch slot {
		case 1:
			first = plan
			early = in.Approval.ExpectedDevice
		case 3:
			selected = plan
			selectedReceipt = st.prior
		case 5:
			intermediate = plan
		case 8:
			late = in.Approval.ExpectedDevice
		}
	}
	r := st.x.r
	transport := newRouteComparisonReadTransport(t, st.x.host)
	makeSource := func(routes []nexttrust.CandidateDeltaControlBinding) *nexttrust.CandidateDeltaFixtureReader {
		t.Helper()
		reader, err := nexttrust.NewCandidateFixtureOCIReader(transport, st.bindings, st.budget.Roots)
		if err != nil {
			t.Fatal(err)
		}
		source, err := nexttrust.NewCandidateDeltaFixtureReader(reader, routes, routeEntryCount(routes))
		if err != nil {
			t.Fatal(err)
		}
		return source
	}
	compact, err := nexttrust.CurrentCandidateScaleRouteBindings(makeSource(st.routes), st.prior)
	if err != nil {
		t.Fatal(err)
	}
	for i := range len(compact) - 1 {
		if len(compact[i].Retained) != 0 {
			t.Fatal("old route hint remained")
		}
	}
	source := makeSource(compact)
	writes := r.publicationCounts()
	pin, err := st.store.Read(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	val, err := st.prior.Value()
	if err != nil || pin.Value != val {
		t.Fatal("pin", err)
	}
	m0, b0, _ := r.counts()
	witness, err := nexttrust.BuildHistoricalControlWitnessForTest(t.Context(), source, initial, st.prior, b, 4096)
	if err != nil || witness == nil {
		t.Fatal("archive", err)
	}
	m1, b1, _ := r.counts()
	t.Logf("actual known-chain audit of 9 permanent Anchor owners: GET %d manifests/%d blobs; old maps absent", m1-m0, b1-b0)
	target := selected.Cut.Anchor.Owner
	check := func(device nextwire.DeviceID, wantWriter bool) {
		t.Helper()
		m0, b0, _ := r.counts()
		role, err := nexttrust.ObserveHistoricalControlRoleForTest(t.Context(), source, witness, initial, st.prior, target, device, b)
		if err != nil || role == nil || role.Sequence != 3 || role.Writer != wantWriter {
			t.Fatal("historical role", role, err)
		}
		m1, b1, _ := r.counts()
		t.Logf("verified older selected role seq3 writer=%t GET %d/%d", wantWriter, m1-m0, b1-b0)
	}
	cmp := routeComparison{s: st}
	// Simulate unavailable historical data plane roots only in the
	// local fixture, while the permanent control remains accessible.
	snap := historicalFixtureManifestPath(t, st.bindings, selected.Cut.Snapshot)
	cov := historicalFixtureManifestPath(t, st.bindings, selected.Cut.Coverage)
	snapBlob := "/v2/" + testDataRepo + "/blobs/" + digest.FromBytes(selected.Bundles[1].Objects[0]).String()
	covBlob := "/v2/" + testControlRepo + "/blobs/" + digest.FromBytes(selected.Bundles[2].Objects[0]).String()
	cmp.withDamagedRetainedObject(t, snap, false, func() {
		cmp.withDamagedRetainedObject(t, cov, false, func() {
			cmp.withDamagedRetainedObject(t, snapBlob, false, func() {
				cmp.withDamagedRetainedObject(t, covBlob, false, func() {
					gm0, gb0, _ := r.counts()
					rebuilt, e := nexttrust.BuildHistoricalControlWitnessForTest(t.Context(), source, initial, st.prior, b, 4096)
					if e != nil || rebuilt == nil {
						t.Fatal("post-GC witness reconstruction", e)
					}
					gm1, gb1, _ := r.counts()
					t.Logf("post-GC rebuilt permanent-only witness GET %d/%d", gm1-gm0, gb1-gb0)
					witness = rebuilt
					check(initial.Device, true)
					check(early, false)
				})
			})
		})
	})
	expectFailure := func(src *nexttrust.CandidateDeltaFixtureReader, init *nexttrust.CandidateFixtureInput, current *nexttrust.CandidateScaleAuthorityReceipt, anchor nextwire.RecordRef, device nextwire.DeviceID) {
		t.Helper()
		if role, e := nexttrust.ObserveHistoricalControlRoleForTest(t.Context(), src, witness, init, current, anchor, device, b); role != nil || e == nil {
			t.Fatal("invalid historical role accepted", e)
		}
	}
	// A later-admitted device is not an old authenticated writer or reader.
	expectFailure(source, initial, st.prior, target, late)
	expectFailure(makeSource(compact), initial, st.prior, target, early)
	expectFailure(source, initial, selectedReceipt, target, early)
	bad := target
	bad.Object[0] ^= 1
	expectFailure(source, initial, st.prior, bad, early)
	_, wrong := fixtureDeviceSeed(t, 203)
	wrongInitial := *initial
	wrongInitial.Identity = wrong.Identity
	expectFailure(source, &wrongInitial, st.prior, target, early)
	if w, e := nexttrust.BuildHistoricalControlWitnessForTest(t.Context(), source, initial, st.prior, b, 1); w != nil || e == nil {
		t.Fatal("archive budget accepted", e)
	}
	// Actual selected card belongs to the first admission's permanent
	// owner. Its directory entry does not prove present blob liveness.
	card := "/v2/" + testControlRepo + "/blobs/sha256:" + hex.EncodeToString(early[:])
	cmp.withDamagedRetainedObject(t, card, false, func() { expectFailure(source, initial, st.prior, target, early) })
	oldManifest := historicalFixtureManifestPath(t, st.bindings, first.Cut.Anchor)
	cmp.withDamagedRetainedObject(t, oldManifest, false, func() {
		expectFailure(source, initial, st.prior, target, early)
		if w, e := nexttrust.BuildHistoricalControlWitnessForTest(t.Context(), source, initial, st.prior, b, 4096); w != nil || e == nil {
			t.Fatal("missing owner accepted", e)
		}
	})
	cmp.withDamagedRetainedObject(t, oldManifest, true, func() {
		expectFailure(source, initial, st.prior, target, early)
		if w, e := nexttrust.BuildHistoricalControlWitnessForTest(t.Context(), source, initial, st.prior, b, 4096); w != nil || e == nil {
			t.Fatal("corrupt owner accepted", e)
		}
	})
	check(early, false)
	observeContinuity := func(signer, author nextwire.DeviceID) (*nexttrust.HistoricalWriterContinuityForTest, error) {
		t.Helper()
		return nexttrust.ObserveHistoricalWriterContinuityForTest(t.Context(), source, witness, initial, st.prior, target, signer, author, b)
	}
	cm0, cb0, _ := r.counts()
	continuous, e := observeContinuity(initial.Device, initial.Device)
	cm1, cb1, _ := r.counts()
	if e != nil || continuous == nil || continuous.State != nexttrust.HistoricalWriterContinuousKnownChainForTest || continuous.Checked != 6 || continuous.StopSequence != 8 {
		t.Fatal("known-chain writer continuity", continuous, e)
	}
	t.Logf("exact known seq3..8 writer continuity %d complete positions GET %d/%d; not import proof", continuous.Checked, cm1-cm0, cb1-cb0)
	absent, e := observeContinuity(initial.Device, early)
	if e != nil || absent == nil || absent.State != nexttrust.HistoricalWriterRightAbsentForTest || absent.StopSequence != 3 {
		t.Fatal("named original author lacks write right", absent, e)
	}
	future, e := observeContinuity(initial.Device, late)
	if e == nil || future == nil || future.State != nexttrust.HistoricalWriterUnknownForTest {
		t.Fatal("future author accepted", future, e)
	}
	missingMiddle := historicalFixtureManifestPath(t, st.bindings, intermediate.Cut.Anchor)
	cmp.withDamagedRetainedObject(t, missingMiddle, false, func() {
		check(initial.Device, true)
		// Both endpoints can still be independently read. They cannot
		// establish continuity through the missing intermediate Anchor.
		last, e := nexttrust.ObserveHistoricalControlRoleForTest(t.Context(), source, witness, initial, st.prior, val.Anchor, initial.Device, b)
		if e != nil || last == nil || !last.Writer {
			t.Fatal("current endpoint unavailable", last, e)
		}
		unknown, e := observeContinuity(initial.Device, initial.Device)
		if e == nil || unknown == nil || unknown.State != nexttrust.HistoricalWriterUnknownForTest || unknown.Checked != 2 || unknown.StopSequence != 5 {
			t.Fatal("missing middle did not remain unknown", unknown, e)
		}
		t.Log("both endpoint writers verified; intermediate seq5 missing: Unknown after two complete positions")
	})
	if out, e := nexttrust.ReadCandidateScaleAuthorityStatus(t.Context(), source, initial, st.prior, b); e != nil || out == nil || out.Pin != val {
		t.Fatal("current status changed", e)
	}
	after, err := st.store.Read(t.Context())
	if err != nil || after == nil || *after != *pin || r.publicationCounts() != writes {
		t.Fatal("historical observation wrote", err)
	}
	if _, err = st.store.ReadIssuance(t.Context()); !errors.Is(err, nextpinlocal.ErrNoCandidateIssuance) {
		t.Fatal(err)
	}
}
