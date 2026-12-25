package nexttrust_test

import (
	"bytes"
	"errors"
	"testing"

	"github.com/enbu-net/enbu/pkg/artifact/nexttrust"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
)

func TestCandidateDirectContentLocatorLocalExactNoOwnershipClaim(t *testing.T) {
	t.Parallel()
	f := buildMultiFixture(t, multiFixtureOptions{})
	r, registry := newFixtureOCIReader(t, &f, fixtureOCIOptions{})
	raw := f.bundles[2].Objects[1]
	ref, err := nextwire.MakeCandidateContentLocator(raw, limit)
	if err != nil {
		t.Fatal(err)
	}
	got, err := r.ReadCandidateContentWithoutOwnership(t.Context(), nexttrust.CandidateFixtureControl, &ref, limit)
	if err != nil || !bytes.Equal(got, raw) {
		t.Fatal(err)
	}
	m, bg, other := registry.counts()
	if m != 0 || bg != 1 || other != 0 {
		t.Fatal("one explicit blob GET", m, bg, other)
	}
	bad := ref
	bad.Object[0] ^= 1
	if got, err = r.ReadCandidateContentWithoutOwnership(t.Context(), nexttrust.CandidateFixtureControl, &bad, limit); got != nil || !errors.Is(err, nexttrust.ErrReference) {
		t.Fatal(err)
	}
	bad = ref
	bad.Transport[0] ^= 1
	if got, err = r.ReadCandidateContentWithoutOwnership(t.Context(), nexttrust.CandidateFixtureControl, &bad, limit); got != nil || err == nil {
		t.Fatal(err)
	}
	bad = ref
	bad.Size++
	if got, err = r.ReadCandidateContentWithoutOwnership(t.Context(), nexttrust.CandidateFixtureControl, &bad, limit); got != nil || err == nil {
		t.Fatal(err)
	}
	if got, err = r.ReadCandidateContentWithoutOwnership(t.Context(), nexttrust.CandidateFixtureData, &ref, limit); got != nil || err == nil {
		t.Fatal("wrong placement", err)
	}
	if got, err = r.ReadCandidateContentWithoutOwnership(t.Context(), nexttrust.CandidateFixtureControl, &ref, len(raw)-1); got != nil || !errors.Is(err, nextwire.ErrPayloadBudget) {
		t.Fatal(err)
	}
	m, _, other = registry.counts()
	if m != 0 || other != 0 {
		t.Fatal("unexpected search or manifest GET", m, other)
	}
}
