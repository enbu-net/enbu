package nexttrust_test

import (
	"bytes"
	"crypto/sha512"
	"testing"

	"github.com/enbu-net/enbu/pkg/artifact/nextfixtureoci"
	"github.com/enbu-net/enbu/pkg/artifact/nexttrust"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
)

func TestCandidateNormalHandoverOwnRootsSurviveLocalRetirement(t *testing.T) {
	t.Parallel()
	f := buildHandoverFixture(t, handoverOptions{})
	r := newPublishingRegistry()
	pub, host := useFixturePublisher(t, r)
	b := publicationBudget(len(f.fixture.bundles), nextfixtureoci.ReuseUploadedBlobInOperation)
	receipt, err := pub.Publish(t.Context(), f.fixture.bundles, f.fixture.locators, b)
	if err != nil || receipt == nil {
		t.Fatal(err)
	}
	fresh := func() *nexttrust.CandidateFixtureOCIReader {
		t.Helper()
		reader, err := nextfixtureoci.NewLocalReader(host, testControlRepo, testDataRepo, receipt.Bindings, b.Roots)
		if err != nil {
			t.Fatal(err)
		}
		return reader
	}
	if out, err := nexttrust.RunCandidateFixtureHandover(t.Context(), fresh(), &f.input, removalBudget()); err != nil || out == nil {
		t.Fatal(out, err)
	}
	checkSurvivor := func(reader *nexttrust.CandidateFixtureOCIReader) {
		t.Helper()
		for _, i := range []int{11, 13} {
			for _, raw := range f.fixture.bundles[i].Objects {
				got, err := reader.ReadExactObject(t.Context(), &f.fixture.locators[i], nextwire.ObjectID(sha512.Sum384(raw)), len(raw))
				if err != nil || !bytes.Equal(got, raw) {
					t.Fatal(err)
				}
			}
		}
	}
	checkSurvivor(fresh())
	// Local graph semantics only. Retire the covered old Commit, old
	// Snapshot and two old Coverage roots. No permanent Anchor/Grant
	// root is deleted and no production deletion plan is asserted.
	for _, i := range []int{5, 7} {
		r.retireFlatLocalFixture(t, testDataRepo, receipt.Bindings[i].Manifest)
	}
	for _, i := range []int{4, 8} {
		r.retireFlatLocalFixture(t, testControlRepo, receipt.Bindings[i].Manifest)
	}
	reader := fresh()
	checkSurvivor(reader)
	for _, i := range []int{4, 5, 7, 8} {
		raw := f.fixture.bundles[i].Objects[0]
		if got, err := reader.ReadExactObject(t.Context(), &f.fixture.locators[i], nextwire.ObjectID(sha512.Sum384(raw)), len(raw)); err == nil || got != nil {
			t.Fatal("retired root unexpectedly available", i)
		}
	}
}
