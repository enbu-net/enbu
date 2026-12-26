package nexttrust_test

import (
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/enbu-net/enbu/pkg/artifact/nextfixtureoci"
	"github.com/enbu-net/enbu/pkg/artifact/nexttrust"
)

func checkBootstrapShards(t *testing.T, f candidateBuilt, members []fixtureMember, in *nexttrust.CandidateFixtureInput, b nexttrust.CandidateFixtureBudget, expected *nexttrust.CandidateFixtureReplayResult) {
	t.Helper()
	for _, groups := range []uint8{2, 4, 16} {
		budget := nexttrust.CandidateOCIBudget{MaxRoots: 32, MaxManifestBytes: 8 << 20, MaxObjectsPerRoot: 4096}
		plan, err := nexttrust.BuildCandidateBootstrapShardsForTest(&f.bundles[2], in.Anchor, groups, members[0].device.signer, budget)
		if err != nil {
			t.Fatal(err)
		}
		base := &candidateBuilt{}
		for i, root := range f.bundles {
			if i == 2 {
				continue
			}
			base.bundles = append(base.bundles, root)
			base.locators = append(base.locators, f.locators[i])
		}
		reg, bindings := fixtureOCIRegistryFor(t, base, fixtureOCIOptions{})
		addBootstrapShardRoots(reg, plan)
		server := httptest.NewServer(reg)
		source, err := nextfixtureoci.NewLocalReader(strings.TrimPrefix(server.URL, "http://"), testControlRepo, testDataRepo, bindings, budget)
		if err != nil {
			server.Close()
			t.Fatal(err)
		}
		// Directory and every shard are addressed by exact signed manifest
		// refs; no original oversize flat root exists on this registry.
		out, err := nexttrust.RunCandidateBootstrapShardedReplayForTest(t.Context(), source, plan.Directory, plan.DirectoryObject, in, b)
		if err != nil || out == nil || out.ViewDigest != expected.ViewDigest {
			server.Close()
			t.Fatal(groups, out, err)
		}
		m, blob, other := reg.counts()
		if other != 0 {
			server.Close()
			t.Fatal("non-read request")
		}
		t.Logf("bootstrap %d prefix shards: largest %d descriptors, actual control+directory manifests %dB, cold total GET%d manifests/%d blobs (%d/%d bytes)", groups, plan.MaxObjects, plan.ManifestBytes, m, blob, reg.manifestBytes, reg.blobBytes)
		var bm, bb, bmb, bbb int
		fresh, err := nexttrust.CheckCandidateBootstrapShardedFreshForTest(t.Context(), source, plan.Directory, plan.DirectoryObject, in, b, func() { bm, bb, _ = reg.counts(); bmb, bbb = reg.manifestBytes, reg.blobBytes })
		if err != nil || fresh == nil || fresh.View != expected.ViewDigest || fresh.RosterBootstrapPages != 0 {
			server.Close()
			t.Fatal(groups, fresh, err)
		}
		m1, b1, o1 := reg.counts()
		if o1 != other {
			server.Close()
			t.Fatal("fresh nonread")
		}
		t.Logf("bootstrap %d shards: fresh cache-empty selected replay GET%d/%d (%d/%d bytes); initial full proof GET%d/%d separately; fresh HPKE%d selected roster%d, no repeated complete roster pages", groups, m1-bm, b1-bb, reg.manifestBytes-bmb, reg.blobBytes-bbb, bm-m, bb-blob, fresh.HPKE, fresh.RolePages)
		// Remove an entire signed shard manifest; fresh complete-directory
		// audit must fail closed without scanning any other roots.
		path := "/v2/" + testControlRepo + "/manifests/" + plan.Roots[0].Manifest.Digest.String()
		reg.mu.Lock()
		saved := reg.responses[path]
		delete(reg.responses, path)
		reg.mu.Unlock()
		if out, err := nexttrust.RunCandidateBootstrapShardedReplayForTest(t.Context(), source, plan.Directory, plan.DirectoryObject, in, b); out != nil || err == nil {
			server.Close()
			t.Fatal("missing shard accepted")
		}
		reg.mu.Lock()
		reg.responses[path] = saved
		reg.mu.Unlock()
		// Corrupt directory transport blob without modifying signed bytes
		// or expected digest. Descriptor verification must deny.
		dir := plan.Roots[len(plan.Roots)-1].Blobs[0]
		path = "/v2/" + testControlRepo + "/blobs/" + dir.Descriptor.Digest.String()
		reg.mu.Lock()
		saved = reg.responses[path]
		bad := saved
		bad.body = append([]byte(nil), bad.body...)
		bad.body[0] ^= 1
		reg.responses[path] = bad
		reg.mu.Unlock()
		if out, err := nexttrust.RunCandidateBootstrapShardedReplayForTest(t.Context(), source, plan.Directory, plan.DirectoryObject, in, b); out != nil || err == nil {
			server.Close()
			t.Fatal("wrong directory accepted")
		}
		server.Close()
	}
}

func TestCandidateBootstrapDirectoryWrongSigner(t *testing.T) {
	t.Parallel()
	opt := multiFixtureOptions{count: 5, depth: 2}
	members := multiMembers(t, opt)
	f := buildMultiFixtureWithMembers(t, opt, members)
	b := nexttrust.CandidateOCIBudget{MaxRoots: 16, MaxManifestBytes: 8 << 20, MaxObjectsPerRoot: 4096}
	plan, err := nexttrust.BuildCandidateBootstrapShardsForTest(&f.bundles[2], f.in.Anchor, 2, members[1].device.signer, b)
	if err != nil {
		t.Fatal(err)
	}
	base := &candidateBuilt{}
	for i, root := range f.bundles {
		if i == 2 {
			continue
		}
		base.bundles = append(base.bundles, root)
		base.locators = append(base.locators, f.locators[i])
	}
	reg, bindings := fixtureOCIRegistryFor(t, base, fixtureOCIOptions{})
	addBootstrapShardRoots(reg, plan)
	server := httptest.NewServer(reg)
	t.Cleanup(server.Close)
	source, err := nextfixtureoci.NewLocalReader(strings.TrimPrefix(server.URL, "http://"), testControlRepo, testDataRepo, bindings, b)
	if err != nil {
		t.Fatal(err)
	}
	if out, err := nexttrust.RunCandidateBootstrapShardedReplayForTest(t.Context(), source, plan.Directory, plan.DirectoryObject, &f.in, candidateBudget); out != nil || err == nil {
		t.Fatal("valid transport but wrong authority signature accepted", out, err)
	}
}
func addBootstrapShardRoots(reg *fixtureOCIRegistry, plan *nexttrust.CandidateBootstrapShardFixtureForTest) {
	for _, root := range plan.Roots {
		prefix := "/v2/" + testControlRepo
		reg.responses[prefix+"/manifests/"+root.Manifest.Digest.String()] = fixtureOCIResponse{body: root.ManifestBytes, media: root.Manifest.MediaType, digest: root.Manifest.Digest}
		for _, blob := range root.Blobs {
			reg.responses[prefix+"/blobs/"+blob.Descriptor.Digest.String()] = fixtureOCIResponse{body: blob.Bytes, media: blob.Descriptor.MediaType, digest: blob.Descriptor.Digest}
		}
	}
}
