package nexttrust_test

import (
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/enbu-net/enbu/pkg/artifact/nextfixtureoci"
	"github.com/enbu-net/enbu/pkg/artifact/nexttrust"
)

func TestCandidateWarmPermanentEvidenceStillReadsExactBlob(t *testing.T) {
	t.Parallel()
	for _, corrupt := range []bool{false, true} {
		name := "missing"
		if corrupt {
			name = "corrupt"
		}
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			opt := multiFixtureOptions{count: 5, depth: 2}
			members := multiMembers(t, opt)
			f := buildMultiFixtureWithMembers(t, opt, members)
			initial := treeEditInitial(f, &members[0])
			in := &nexttrust.CandidateScaleAdmissionForTestInput{Initial: initial, Coverage: f.locators[4]}
			registry, bindings := fixtureOCIRegistryFor(t, &f, fixtureOCIOptions{})
			srv := httptest.NewServer(registry)
			t.Cleanup(srv.Close)
			base, err := nextfixtureoci.NewLocalReader(strings.TrimPrefix(srv.URL, "http://"), testControlRepo, testDataRepo, bindings, nexttrust.CandidateOCIBudget{MaxRoots: 16, MaxManifestBytes: 8 << 20, MaxObjectsPerRoot: 4096})
			if err != nil {
				t.Fatal(err)
			}
			altered := false
			hook := func(digest string) {
				path := "/v2/" + testControlRepo + "/blobs/" + digest
				registry.mu.Lock()
				defer registry.mu.Unlock()
				blob, ok := registry.responses[path]
				if !ok {
					return
				}
				altered = true
				if !corrupt {
					delete(registry.responses, path)
					return
				}
				blob.body = append([]byte(nil), blob.body...)
				blob.body[0] ^= 1
				registry.responses[path] = blob
			}
			rejected, err := nexttrust.CandidateRejectWarmPermanentBlobForTest(t.Context(), base, in, hook, candidateBudget)
			if err != nil || !altered || !rejected {
				t.Fatal(altered, rejected, err)
			}
		})
	}
}

func TestCandidateWarmManifestEvidenceIsNotRootLiveness(t *testing.T) {
	t.Parallel()
	opt := multiFixtureOptions{count: 5, depth: 2}
	members := multiMembers(t, opt)
	f := buildMultiFixtureWithMembers(t, opt, members)
	initial := treeEditInitial(f, &members[0])
	in := &nexttrust.CandidateScaleAdmissionForTestInput{Initial: initial, Coverage: f.locators[4]}
	registry, bindings := fixtureOCIRegistryFor(t, &f, fixtureOCIOptions{})
	srv := httptest.NewServer(registry)
	t.Cleanup(srv.Close)
	base, err := nextfixtureoci.NewLocalReader(strings.TrimPrefix(srv.URL, "http://"), testControlRepo, testDataRepo, bindings, nexttrust.CandidateOCIBudget{MaxRoots: 16, MaxManifestBytes: 8 << 20, MaxObjectsPerRoot: 4096})
	if err != nil {
		t.Fatal(err)
	}
	removed := false
	hook := func(digest string) {
		path := "/v2/" + testControlRepo + "/manifests/" + digest
		registry.mu.Lock()
		defer registry.mu.Unlock()
		if _, ok := registry.responses[path]; ok {
			removed = true
			delete(registry.responses, path)
		}
	}
	distinguish, err := nexttrust.CandidateObserveWarmManifestLossForTest(t.Context(), base, in, hook, candidateBudget)
	if !removed || !distinguish || err != nil {
		t.Fatal(removed, distinguish, err)
	}
}
