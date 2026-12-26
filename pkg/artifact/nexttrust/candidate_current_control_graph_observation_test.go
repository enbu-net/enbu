package nexttrust_test

import (
	"errors"
	"maps"
	"slices"
	"testing"

	"github.com/enbu-net/enbu/pkg/artifact/nextfixtureoci"
	"github.com/enbu-net/enbu/pkg/artifact/nextpinlocal"
	"github.com/enbu-net/enbu/pkg/artifact/nexttrust"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
	"github.com/opencontainers/go-digest"
)

func TestCandidateCurrentControlGraphObservation60(t *testing.T) {
	t.Parallel()
	st := newPublicPositionalSeries(t)
	st.budget = publicationBudget(5+1+60*4+3, nextfixtureoci.ReuseUploadedBlobInOperation)
	r := st.x.r
	transport, err := nextfixtureoci.NewLocalReadTransport(st.x.host, testControlRepo, testDataRepo)
	if err != nil {
		t.Fatal(err)
	}
	source := func(routes []nexttrust.CandidateDeltaControlBinding) *nexttrust.CandidateDeltaFixtureReader {
		t.Helper()
		reader, e := nexttrust.NewCandidateFixtureOCIReader(transport, st.bindings, st.budget.Roots)
		if e != nil {
			t.Fatal(e)
		}
		delta, e := nexttrust.NewCandidateDeltaFixtureReader(reader, routes, routeEntryCount(routes))
		if e != nil {
			t.Fatal(e)
		}
		return delta
	}
	initial := &st.x.f.input.Initial
	b := st.x.f.budget.Fixture
	observe := func(src *nexttrust.CandidateDeltaFixtureReader, prior *nexttrust.CandidateScaleAuthorityReceipt) *nexttrust.CandidateCurrentControlObservationForTest {
		t.Helper()
		obs, e := nexttrust.CandidateObserveCurrentControlForTest(t.Context(), src, initial, prior, b)
		if e != nil {
			t.Fatal("oracle", e)
		}
		return obs
	}
	obs := observe(source(st.routes), st.prior)
	if obs.People != 1 || obs.Devices != 1 || obs.Owned != len(obs.IDs) || obs.Retained != 0 || obs.HistoricalHints != 0 {
		t.Fatal("genesis", obs)
	}
	t.Logf("1 person live=%d owned=%d retained=%d historical hints=%d", len(obs.IDs), obs.Owned, obs.Retained, obs.HistoricalHints)
	projected := obs.IDs
	var lastOld *nexttrust.CandidateScaleAuthorityReceipt
	var lastOldSrc *nexttrust.CandidateDeltaFixtureReader
	var lastInput *nexttrust.CandidateScaleAdmissionInput
	for slot := uint64(1); slot <= 60; slot++ {
		in := st.newJoin(t, slot)
		old := st.prior
		oldSrc := source(slices.Clone(st.routes))
		st.step(t, in)
		lastOld, lastOldSrc, lastInput = old, oldSrc, in
		currentSrc := source(st.routes)
		writes := r.publicationCounts()
		m0, b0, _ := r.counts()
		delta, e := nexttrust.CandidateObserveCurrentControlDeltaForTest(t.Context(), oldSrc, currentSrc, initial, old, st.prior, in, b)
		if e != nil {
			t.Fatal(slot, "delta", e)
		}
		m1, b1, _ := r.counts()
		beforeProjection := projected
		projected, e = nexttrust.ApplyCandidateCurrentControlDeltaForTest(beforeProjection, delta)
		if e != nil {
			t.Fatal(slot, "projection", e)
		}
		obs = observe(currentSrc, st.prior)
		m2, b2, _ := r.counts()
		if !maps.Equal(projected, obs.IDs) {
			t.Fatalf("slot %d projected %d != oracle %d", slot, len(projected), len(obs.IDs))
		}
		if obs.People != int(slot+1) || obs.Devices != int(slot+1) || obs.Owned+obs.Retained != len(obs.IDs) || obs.HistoricalHints+obs.Retained != len(st.routes[len(st.routes)-1].Retained) {
			t.Fatal(slot, "counts")
		}
		if writes != r.publicationCounts() {
			t.Fatal("observation wrote provider")
		}
		if _, e = st.store.ReadIssuance(t.Context()); !errors.Is(e, nextpinlocal.ErrNoCandidateIssuance) {
			t.Fatal(slot, e)
		}
		if slot == 60 {
			// An incomplete delta must not be mistaken for the independent oracle.
			incomplete := &nexttrust.CandidateCurrentControlDeltaForTest{Removed: maps.Clone(delta.Removed), Added: maps.Clone(delta.Added)}
			for id := range incomplete.Added {
				delete(incomplete.Added, id)
				break
			}
			filtered, err := nexttrust.ApplyCandidateCurrentControlDeltaForTest(beforeProjection, incomplete)
			if err != nil {
				t.Fatal(err)
			}
			if maps.Equal(filtered, obs.IDs) {
				t.Fatal("incomplete delta matches oracle")
			}
		}
		if slot == 3 || slot == 4 || slot == 15 || slot == 16 || slot == 60 {
			t.Logf("%d people live=%d owned=%d retained=%d historical hints=%d removed=%d added=%d delta GET=%d/%d oracle GET=%d/%d", slot+1, len(obs.IDs), obs.Owned, obs.Retained, obs.HistoricalHints, len(delta.Removed), len(delta.Added), m1-m0, b1-b0, m2-m1, b2-b1)
		}
	}
	// Deliberately omit a live historical-owned object from the actual loopback provider.
	finalSource := source(st.routes)
	originalPin, err := st.store.Read(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	writes := r.publicationCounts()
	badInput := *lastInput
	badInput.Person = nextwire.PersonID{}
	if v, e := nexttrust.CandidateObserveCurrentControlDeltaForTest(t.Context(), lastOldSrc, finalSource, initial, lastOld, st.prior, &badInput, b); e == nil || v != nil {
		t.Fatal("wrong selection accepted", e)
	}
	var oldBlob string
	for _, raw := range st.x.f.bundles[2].Objects {
		pack, id, e := nextwire.DecodePack(raw, b.MaxPackBytes)
		if e == nil && pack.Content == nextwire.TreeLeaf && obs.IDs[id] != 0 {
			oldBlob = "/v2/" + testControlRepo + "/blobs/" + digest.FromBytes(raw).String()
			break
		}
	}
	if oldBlob == "" {
		t.Fatal("no live old leaf")
	}
	cmp := routeComparison{s: st}
	cmp.withDamagedRetainedObject(t, oldBlob, false, func() {
		if v, e := nexttrust.CandidateObserveCurrentControlForTest(t.Context(), finalSource, initial, st.prior, b); e == nil || v != nil {
			t.Fatal("missing live old leaf accepted", e)
		}
	})
	restored := observe(finalSource, st.prior)
	finalPin, err := st.store.Read(t.Context())
	if err != nil || finalPin == nil || *finalPin != *originalPin || r.publicationCounts() != writes || !maps.Equal(restored.IDs, obs.IDs) {
		t.Fatal("negative observation changed state", err)
	}
}
