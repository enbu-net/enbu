package nexttrust_test

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"testing"

	"github.com/enbu-net/enbu/pkg/artifact/nextpinlocal"
	"github.com/enbu-net/enbu/pkg/artifact/nextrepo"
	"github.com/enbu-net/enbu/pkg/artifact/nexttrust"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
)

type historicalLateFixtureView struct {
	source  *nexttrust.CandidateDeltaFixtureReader
	witness *nexttrust.HistoricalControlWitnessForTest
}

func makeHistoricalLateFixtureView(t *testing.T, st *publicPositionalSeries) *historicalLateFixtureView {
	t.Helper()
	tr := newRouteComparisonReadTransport(t, st.x.host)
	reader, e := nexttrust.NewCandidateFixtureOCIReader(tr, st.bindings, st.budget.Roots)
	if e != nil {
		t.Fatal(e)
	}
	full, e := nexttrust.NewCandidateDeltaFixtureReader(reader, st.routes, routeEntryCount(st.routes))
	if e != nil {
		t.Fatal(e)
	}
	compact, e := nexttrust.CurrentCandidateScaleRouteBindings(full, st.prior)
	if e != nil {
		t.Fatal(e)
	}
	src, e := nexttrust.NewCandidateDeltaFixtureReader(reader, compact, routeEntryCount(compact))
	if e != nil {
		t.Fatal(e)
	}
	w, e := nexttrust.BuildHistoricalControlWitnessForTest(t.Context(), src, &st.x.f.input.Initial, st.prior, st.x.f.budget.Fixture, 4096)
	if e != nil {
		t.Fatal(e)
	}
	return &historicalLateFixtureView{source: src, witness: w}
}

func TestHistoricalActualLateSourceCoverageHorizon(t *testing.T) {
	t.Parallel()
	st := newPublicPositionalSeries(t)
	x := st.x
	initial := &x.f.input.Initial
	req := &nexttrust.CandidateCreationInput{Metadata: nextwire.Metadata{Name: "synthetic withheld offline creation", MediaType: "application/octet-stream", Merge: nextwire.MergeOpaque, Tags: []string{}, Annotations: map[string]string{}}, Data: []byte("synthetic withheld local value")}
	before := x.r.publicationCounts()
	late, e := nextrepo.PrepareCandidateCreation(t.Context(), x.f.source, initial, x.f.device.signer, req, nexttrust.CandidateCreationBudget(x.f.budget))
	if e != nil || late == nil || late.Commit == x.f.creation.Commit || x.r.publicationCounts() != before {
		t.Fatal("withheld creation", e)
	}
	covered := x.f.creation.Locator
	genesis := initial.Anchor.Owner
	var covers []nexttrust.CandidateFixtureLocator
	view := makeHistoricalLateFixtureView(t, st)
	observe := func(anchor nextwire.RecordRef, loc nexttrust.CandidateFixtureLocator, locs []nexttrust.CandidateFixtureLocator) (*nexttrust.HistoricalLateSourceObservationForTest, error) {
		t.Helper()
		writes := x.r.publicationCounts()
		prior, e := st.store.Read(t.Context())
		if e != nil {
			t.Fatal(e)
		}
		out, err := nexttrust.ObserveHistoricalLateSourceForTest(t.Context(), view.source, view.witness, initial, st.prior, anchor, loc, locs, x.f.budget.Fixture)
		after, e := st.store.Read(t.Context())
		if e != nil || after == nil || *after != *prior || writes != x.r.publicationCounts() {
			t.Fatal("observation changed pin/provider", e)
		}
		if _, e = st.store.ReadIssuance(t.Context()); !errors.Is(e, nextpinlocal.ErrNoCandidateIssuance) {
			t.Fatal(e)
		}
		return out, err
	}
	assertState := func(loc nexttrust.CandidateFixtureLocator, state nexttrust.HistoricalLateCoverageStateForTest, cuts, positions uint64) {
		t.Helper()
		m0, b0, _ := x.r.counts()
		out, e := observe(genesis, loc, covers)
		if e != nil || out == nil || !out.SourceAuthenticated || out.Coverage != state || out.CheckedCuts != cuts || out.WriterState != nexttrust.HistoricalWriterContinuousKnownChainForTest || out.WriterPositions != positions {
			t.Fatal("exact historical state", out, e)
		}
		m1, b1, _ := x.r.counts()
		t.Logf("source genesis pinned seq%d status=%d checked coverage=%d writer positions=%d GET%d/%d", positions-1, state, cuts, positions, m1-m0, b1-b0)
	}
	assertState(covered, nexttrust.HistoricalLatePendingCurrentForTest, 0, 1)
	plan1 := st.step(t, st.newJoin(t, 1))
	covers = append(covers, plan1.Cut.Coverage)
	// The second genuine signed genesis creation stayed local until
	// after the first cut. It is absent from that cut's covered set.
	published, e := x.pub.Publish(t.Context(), []nexttrust.CandidateFixtureBundle{late.Bundle}, []nexttrust.CandidateFixtureLocator{late.Locator}, st.budget)
	if e != nil || published == nil {
		t.Fatal("late local fixture publication", e)
	}
	st.bindings = append(st.bindings, published.Bindings...)
	view = makeHistoricalLateFixtureView(t, st)
	assertState(covered, nexttrust.HistoricalLateCoveredForTest, 1, 2)
	assertState(late.Locator, nexttrust.HistoricalLateUnlistedKnownWindowForTest, 1, 2)
	plan2 := st.step(t, st.newJoin(t, 2))
	covers = append(covers, plan2.Cut.Coverage)
	view = makeHistoricalLateFixtureView(t, st)
	// Source is immediately before the current signed horizon; the
	// actual retained successor at the horizon still gives coverage.
	assertState(covered, nexttrust.HistoricalLateCoveredForTest, 2, 3)
	assertState(late.Locator, nexttrust.HistoricalLateUnlistedKnownWindowForTest, 2, 3)
	expectUnknown := func(locs []nexttrust.CandidateFixtureLocator, checked uint64) {
		t.Helper()
		out, e := observe(genesis, late.Locator, locs)
		if e == nil || out == nil || !out.SourceAuthenticated || out.Coverage != nexttrust.HistoricalLateUnknownForTest || out.CheckedCuts != checked {
			t.Fatal("missing/incorrect coverage not unknown", out, e)
		}
	}
	expectUnknown(covers[1:], 0)
	expectUnknown([]nexttrust.CandidateFixtureLocator{covers[1], covers[1]}, 0)
	wrongLocator := covers[0]
	wrongLocator.Manifest = covers[1].Manifest
	expectUnknown([]nexttrust.CandidateFixtureLocator{wrongLocator, covers[1]}, 0)
	cmp := routeComparison{s: st}
	path1 := historicalFixtureManifestPath(t, st.bindings, plan1.Cut.Coverage)
	path2 := historicalFixtureManifestPath(t, st.bindings, plan2.Cut.Coverage)
	cmp.withDamagedRetainedObject(t, path1, false, func() { expectUnknown(covers, 0) })
	cmp.withDamagedRetainedObject(t, path2, false, func() { expectUnknown(covers, 1) })
	cmp.withDamagedRetainedObject(t, path2, true, func() { expectUnknown(covers, 1) })
	coverageID := sha256.Sum256(plan2.Bundles[2].Objects[0])
	blob2 := "/v2/" + testControlRepo + "/blobs/sha256:" + hex.EncodeToString(coverageID[:])
	cmp.withDamagedRetainedObject(t, blob2, false, func() { expectUnknown(covers, 1) })
	cmp.withDamagedRetainedObject(t, blob2, true, func() { expectUnknown(covers, 1) })
	// Even a newly published exact descriptor/envelope with the same
	// statement and structurally correct claimed author cannot turn
	// invalid cryptography into an authenticated source.
	decoded, e := nextwire.DecodeCommit(late.Bundle.Objects[0], x.f.budget.Fixture.MaxRecordBytes)
	if e != nil {
		t.Fatal(e)
	}
	sig := decoded.Signature
	sig.Value = bytes.Clone(sig.Value)
	sig.Value[len(sig.Value)-1] ^= 1
	if e = nextwire.VerifyStatementSignature(nextwire.CommitStatement, decoded.Body, sig, x.f.device.card, x.f.budget.Fixture.MaxRecordBytes); e == nil {
		t.Fatal("invalid signature fixture not invalid")
	}
	badWire, badRef, e := nextwire.EncodeCommitEnvelope(decoded.Body, sig, x.f.budget.Fixture.MaxRecordBytes)
	if e != nil || badRef.Statement != late.Commit.Statement || badRef.Object == late.Commit.Object {
		t.Fatal("invalid signature envelope", e)
	}
	badBundle := late.Bundle
	badBundle.Owner = badRef
	badBundle.Objects = append([][]byte(nil), badBundle.Objects...)
	badBundle.Objects[0] = badWire
	_, badLocs, e := nexttrust.BuildCandidateFixtureReader([]nexttrust.CandidateFixtureBundle{badBundle}, nexttrust.CandidateFixtureReaderBudget{MaxRoots: 1, MaxObjects: 8, MaxBytes: 16 << 20})
	if e != nil || len(badLocs) != 1 {
		t.Fatal(e)
	}
	badPublished, e := x.pub.Publish(t.Context(), []nexttrust.CandidateFixtureBundle{badBundle}, badLocs, st.budget)
	if e != nil || badPublished == nil {
		t.Fatal(e)
	}
	st.bindings = append(st.bindings, badPublished.Bindings...)
	view = makeHistoricalLateFixtureView(t, st)
	if v, e := observe(genesis, badLocs[0], covers); v != nil || e == nil {
		t.Fatal("exact physically valid, cryptographically invalid source accepted", e)
	}
	// Historical source and retained Coverage use only their exact
	// own data roots plus permanent control; old Snapshot is unnecessary.
	oldSnapshot := historicalFixtureManifestPath(t, st.bindings, initial.Snapshot)
	oldSnapID := sha256.Sum256(x.f.bundles[3].Objects[0])
	oldSnapBlob := "/v2/" + testDataRepo + "/blobs/sha256:" + hex.EncodeToString(oldSnapID[:])
	cmp.withDamagedRetainedObject(t, oldSnapshot, false, func() {
		cmp.withDamagedRetainedObject(t, oldSnapBlob, false, func() {
			view = makeHistoricalLateFixtureView(t, st)
			assertState(late.Locator, nexttrust.HistoricalLateUnlistedKnownWindowForTest, 2, 3)
		})
	})
	expectUnknown([]nexttrust.CandidateFixtureLocator{late.Locator, covers[1]}, 0)
	// The actual signed source must validate, not merely a caller's
	// claim that it came from a known writer/old Anchor.
	sourceBlob := "/v2/" + testDataRepo + "/blobs/sha256:" + hex.EncodeToString(late.Commit.Object[:])
	sourceManifest := historicalFixtureManifestPath(t, st.bindings, late.Locator)
	cmp.withDamagedRetainedObject(t, sourceManifest, false, func() {
		if v, e := observe(genesis, late.Locator, covers); v != nil || e == nil {
			t.Fatal("missing actual source root accepted", e)
		}
	})
	cmp.withDamagedRetainedObject(t, sourceBlob, true, func() {
		if v, e := observe(genesis, late.Locator, covers); v != nil || e == nil {
			t.Fatal("corrupt signed source accepted", e)
		}
	})
	if v, e := observe(plan2.Cut.Anchor.Owner, late.Locator, covers); v != nil || e == nil {
		t.Fatal("wrong source Anchor accepted", e)
	}
	assertState(late.Locator, nexttrust.HistoricalLateUnlistedKnownWindowForTest, 2, 3)
	plan3 := st.step(t, st.newJoin(t, 3))
	covers = append(covers, plan3.Cut.Coverage)
	view = makeHistoricalLateFixtureView(t, st)
	// Both source records and the old Coverage are physically present
	// but the current signed horizon no longer retains their status.
	assertState(covered, nexttrust.HistoricalLateUnknownForTest, 0, 4)
	assertState(late.Locator, nexttrust.HistoricalLateUnknownForTest, 0, 4)
	cmp.withDamagedRetainedObject(t, path1, false, func() {
		assertState(late.Locator, nexttrust.HistoricalLateUnknownForTest, 0, 4)
	})
}
