package nexttrust_test

import (
	"crypto/sha256"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/enbu-net/enbu/pkg/artifact/nextfixtureoci"
	"github.com/enbu-net/enbu/pkg/artifact/nexttrust"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
	"github.com/opencontainers/go-digest"
)

func TestCandidateScaleRosterChoicesSelectedPageOnly(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	opt := multiFixtureOptions{}
	members := multiMembers(t, opt)
	f := buildMultiFixtureWithMembers(t, opt, members)
	initial := treeEditInitial(f, &members[0])
	reg, bindings := fixtureOCIRegistryFor(t, &f, fixtureOCIOptions{})
	server := httptest.NewServer(reg)
	defer server.Close()
	base, err := nextfixtureoci.NewLocalReader(strings.TrimPrefix(server.URL, "http://"), testControlRepo, testDataRepo, bindings, nexttrust.CandidateOCIBudget{MaxRoots: 16, MaxManifestBytes: 1 << 20, MaxObjectsPerRoot: 128})
	if err != nil {
		t.Fatal(err)
	}
	delta, err := nexttrust.NewCandidateDeltaFixtureReader(base, []nexttrust.CandidateDeltaControlBinding{{Full: initial.Anchor, Owned: initial.Anchor}}, 0)
	if err != nil {
		t.Fatal(err)
	}
	b := candidateBudget
	prior, pages, err := nexttrust.CandidateScaleRosterPriorForTest(ctx, base, &nexttrust.CandidateScaleAdmissionForTestInput{Initial: initial, Coverage: f.locators[4]}, b)
	if err != nil || len(pages) != 3 {
		t.Fatal(pages, err)
	}
	get := func(page int) (*nexttrust.CandidateRosterChoicePage, error) {
		return nexttrust.ReadCandidateScaleRosterChoices(ctx, delta, &initial, prior, page, b)
	}
	own, err := get(0)
	if err != nil || len(own.Choices) != 0 || own.TotalPages != 3 {
		t.Fatal(own, err)
	}
	readonly, err := get(1)
	if err != nil || readonly.Page != 1 || len(readonly.Choices) != 1 || readonly.Choices[0].Writer || len(readonly.Choices[0].Devices) != 1 || readonly.Choices[0].Devices[0] != members[1].device.id {
		t.Fatal(readonly, err)
	}
	// An unrelated authenticated page is intentionally unavailable after
	// complete prior bootstrap. Reading page 2 must not enumerate it.
	var path string
	for _, raw := range f.bundles[2].Objects {
		if nextwire.ObjectID(sha256.Sum256(raw)) == pages[1] {
			path = "/v2/" + testControlRepo + "/blobs/" + digest.FromBytes(raw).String()
			break
		}
	}
	if path == "" {
		t.Fatal("page descriptor missing")
	}
	reg.mu.Lock()
	saved := reg.responses[path]
	delete(reg.responses, path)
	reg.mu.Unlock()
	m0, b0, o0 := reg.counts()
	writer, err := get(2)
	if err != nil || writer.Page != 2 || len(writer.Choices) != 1 || !writer.Choices[0].Writer || len(writer.Choices[0].Devices) != 1 || writer.Choices[0].Devices[0] != members[2].device.id {
		t.Fatal(writer, err)
	}
	m1, b1, o1 := reg.counts()
	if o1 != o0 {
		t.Fatal("non-read request")
	}
	t.Logf("actual signed roster page 2 with unrelated page 1 absent: GET %d manifests / %d blobs", m1-m0, b1-b0)
	if out, e := get(1); out != nil || e == nil {
		t.Fatal("missing selected page accepted", out, e)
	}
	for _, page := range []int{-1, 3, 1000} {
		if out, e := get(page); out != nil || e == nil {
			t.Fatal("out-of-range page accepted", page, out, e)
		}
	}
	reg.mu.Lock()
	reg.responses[path] = saved
	reg.mu.Unlock()
	nonauthority := treeEditInitial(f, &members[1])
	if out, e := nexttrust.ReadCandidateScaleRosterChoices(ctx, delta, &nonauthority, prior, 2, b); out != nil || e == nil {
		t.Fatal("nonauthority list accepted", out, e)
	}
	if out, e := nexttrust.ReadCandidateScaleRosterChoices(ctx, delta, &initial, &nexttrust.CandidateScaleAuthorityReceipt{}, 2, b); out != nil || e == nil {
		t.Fatal("unverified prior accepted", out, e)
	}
}
