package nexttrust_test

import (
	"crypto/hpke"
	"crypto/sha256"
	"encoding/binary"
	"net/http/httptest"
	"slices"
	"sort"
	"strings"
	"testing"

	"github.com/enbu-net/enbu/pkg/age"
	"github.com/enbu-net/enbu/pkg/artifact/nextfixtureoci"
	"github.com/enbu-net/enbu/pkg/artifact/nexttrust"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
)

type fixtureChildKey struct {
	id     nextwire.ObjectID
	public hpke.PublicKey
	index  uint64
}

func fixtureTreeSecret(level, index uint64) [32]byte {
	label := binary.BigEndian.AppendUint64([]byte("public synthetic tree seed"), level)
	return sha256.Sum256(binary.BigEndian.AppendUint64(label, index))
}
func completeFixtureLeaves(t *testing.T, r *nexttrust.RootProof, scope nextwire.ScopeID, members []fixtureMember) ([][]byte, []fixtureChildKey) {
	t.Helper()
	objects := make([][]byte, 0, len(members))
	children := make([]fixtureChildKey, 0, len(members))
	authority := members[0].device.id
	for i := range members {
		m := &members[i]
		seed := fixtureTreeSecret(0, m.slot)
		priv, err := hpke.MLKEM768X25519().DeriveKeyPair(seed[:])
		if err != nil {
			t.Fatal(err)
		}
		wrap, err := age.EncryptForPublicKeys(seed[:], []string{m.device.card.Recipient})
		if err != nil {
			t.Fatal(err)
		}
		wraps := []any{[]any{m.device.id, wrap}}
		for _, x := range m.extra {
			w, err := age.EncryptForPublicKeys(seed[:], []string{x.device.card.Recipient})
			if err != nil {
				t.Fatal(err)
			}
			wraps = append(wraps, []any{x.device.id, w})
		}
		leaf, id := fixturePack(t, r, scope, nextwire.TreeLeaf, fixtureEncode(t, []any{m.slot, m.person, priv.PublicKey().Bytes(), wraps, authority}))
		objects = append(objects, leaf)
		children = append(children, fixtureChildKey{id: id, public: priv.PublicKey(), index: m.slot})
	}
	sort.Slice(children, func(i, j int) bool { return children[i].index < children[j].index })
	return objects, children
}
func completeFixtureLevel(t *testing.T, r *nexttrust.RootProof, scope nextwire.ScopeID, authority nextwire.DeviceID, children []fixtureChildKey, level uint64) ([][]byte, []fixtureChildKey) {
	t.Helper()
	objects := [][]byte{}
	parents := []fixtureChildKey{}
	for start := 0; start < len(children); {
		index := children[start].index / 4
		end := start + 1
		for end < len(children) && children[end].index/4 == index {
			end++
		}
		seed := fixtureTreeSecret(level, index)
		priv, err := hpke.MLKEM768X25519().DeriveKeyPair(seed[:])
		if err != nil {
			t.Fatal(err)
		}
		seals := []any{}
		for j := start; j < end; j++ {
			c := &children[j]
			seals = append(seals, deepSeal(t, r, scope, c.public, c.id, seed[:], level, index, c.index%4))
		}
		pack, id := fixturePack(t, r, scope, nextwire.TreeNode, fixtureEncode(t, []any{uint64(1), level, index, priv.PublicKey().Bytes(), seals, authority}))
		objects = append(objects, pack)
		parents = append(parents, fixtureChildKey{id: id, public: priv.PublicKey(), index: index})
		start = end
	}
	return objects, parents
}

// Complete depth-four fixture: 128 real distinct synthetic persons,
// all occupied branches/key wraps/roster+seat pages actually constructed.
func completeFixtureTree(t *testing.T, r *nexttrust.RootProof, scope nextwire.ScopeID, members []fixtureMember, secret []byte, opt multiFixtureOptions) ([][]byte, nextwire.ObjectID, nextwire.ObjectID) {
	t.Helper()
	authority := members[0].device.id
	objects, children := completeFixtureLeaves(t, r, scope, members)
	refs := make(map[fixtureNodePosition]nextwire.ObjectID)
	for level := uint64(1); level < opt.depth; level++ {
		nodes, parents := completeFixtureLevel(t, r, scope, authority, children, level)
		objects = append(objects, nodes...)
		for i := range parents {
			refs[fixtureNodePosition{opt.depth - level, parents[i].index}] = parents[i].id
		}
		children = parents
	}
	seals := []any{}
	for i := range children {
		c := &children[i]
		seals = append(seals, deepSeal(t, r, scope, c.public, c.id, secret, opt.depth, 0, c.index))
	}
	root, id := fixturePack(t, r, scope, nextwire.TreeRoot, fixtureEncode(t, []any{uint64(1), opt.depth, seals, authority}))
	indexed, pathID := fixtureSparsePaths(t, r, scope, members, id, refs, opt)
	return append(append(objects, root), indexed...), id, pathID
}

func TestCandidateIndexedFull128PersonFixture(t *testing.T) {
	t.Parallel()
	f := buildMultiFixture(t, multiFixtureOptions{depth: 4, indexed: true, count: 128})
	out, err := nexttrust.RunCandidateFixtureReplay(t.Context(), f.reader, &f.in, candidateBudget)
	if err != nil || out == nil || len(out.Applied) != 2 || len(out.Live) != 1 || out.BootstrapRosterPages != 128 || out.RoleRosterPages != 2 || out.ReaderHPKEOpens != 4 || out.RoleTreeObjects != 8 || out.IndexedPathLoads != 1 || out.IndexedPathPageLoads != 2 {
		t.Fatal(out, err)
	}
}

func TestCandidateIndexedActual1000DeviceFixture(t *testing.T) {
	t.Parallel()
	opt := multiFixtureOptions{depth: 5, indexed: true, count: 1000}
	members := multiMembers(t, opt)
	f := buildMultiFixtureWithMembers(t, opt, members)
	budget := candidateBudget
	budget.Payload.MaxBytes = 1 << 20
	out, err := nexttrust.RunCandidateFixtureReplay(t.Context(), f.reader, &f.in, budget)
	if err != nil || out == nil || len(out.Applied) != 2 || len(out.Live) != 1 || out.BootstrapRosterPages != 16 || out.RoleRosterPages != 2 || out.ReaderHPKEOpens != 5 || out.RoleTreeObjects != 10 || out.IndexedPathLoads != 1 || out.IndexedPathPageLoads != 2 {
		t.Fatal(out, err)
	}
	checkDenseTreeEditor(t, f, members, budget)
	checkDensePageEditor(t, f, members, budget)
	checkDenseIntegratedAdmission(t, f, members, budget)
	checkDenseProposedContentLocators(t, f)
}

// 1,000 distinct people, three real distinct synthetic cards and age
// recipients each. This is the first actual 3,000-device fixture, not
// the earlier 1,000-device single-person-card case.
func TestCandidateActual1000People3000Devices(t *testing.T) {
	t.Parallel()
	opt := multiFixtureOptions{depth: 5, indexed: true, count: 1000}
	members := multiMembers(t, opt)
	for i := range members {
		for j := 1; j <= 2; j++ {
			seed := sha256.Sum256(binary.BigEndian.AppendUint64([]byte("synthetic additional device"), uint64(i*2+j)))
			d, p := fixtureDeviceBytes(t, seed[:])
			members[i].extra = append(members[i].extra, fixtureExtraDevice{device: d, pair: p, approval: nextwire.ApprovalID{byte(j + 1)}})
		}
	}
	f := buildMultiFixtureWithMembers(t, opt, members)
	b := candidateBudget
	b.Payload.MaxBytes = 1 << 20
	in := f.in
	in.Device = members[420].extra[1].device.id
	in.Identity = members[420].extra[1].pair.Identity
	out, err := nexttrust.RunCandidateFixtureReplay(t.Context(), f.reader, &in, b)
	if err != nil || out == nil || len(out.Applied) != 2 || len(out.Live) != 1 || out.BootstrapRosterPages != 16 || out.RoleRosterPages != 2 || out.ReaderHPKEOpens != 5 || out.IndexedPathLoads != 1 || out.IndexedPathPageLoads != 2 {
		t.Fatal(out, err)
	}
	// Independently use two more cards of the same person; all actual
	// decrypt/open/replay outputs must agree with the third.
	for _, x := range []fixtureExtraDevice{{device: members[420].device, pair: members[420].pair}, members[420].extra[0]} {
		in.Device = x.device.id
		in.Identity = x.pair.Identity
		v, err := nexttrust.RunCandidateFixtureReplay(t.Context(), f.reader, &in, b)
		if err != nil || v == nil || v.ViewDigest != out.ViewDigest || !slices.Equal(v.Live, out.Live) {
			t.Fatal(v, err)
		}
	}
	// Prior 4096-layer fixture budget must keep rejecting the oversized
	// root. Separately bounded 8192-layer local reader is an explicit
	// scale experiment, not a change to any existing acceptance cap.
	registry, bindings := fixtureOCIRegistryFor(t, &f, fixtureOCIOptions{})
	server := httptest.NewServer(registry)
	t.Cleanup(server.Close)
	host := strings.TrimPrefix(server.URL, "http://")
	cb := nexttrust.CandidateOCIBudget{MaxRoots: 16, MaxManifestBytes: 8 << 20, MaxObjectsPerRoot: 4096}
	low, err := nextfixtureoci.NewLocalReader(host, testControlRepo, testDataRepo, bindings, cb)
	if err != nil {
		t.Fatal(err)
	}
	if v, err := nexttrust.RunCandidateFixtureReplay(t.Context(), low, &in, b); v != nil || err == nil {
		t.Fatal("old local layer budget unexpectedly accepted", v, err)
	}
	m0, b0, o0 := registry.counts()
	mb0, bb0 := registry.manifestBytes, registry.blobBytes
	cb.MaxObjectsPerRoot = 8192
	high, err := nextfixtureoci.NewLocalReader(host, testControlRepo, testDataRepo, bindings, cb)
	if err != nil {
		t.Fatal(err)
	}
	v, err := nexttrust.RunCandidateFixtureReplay(t.Context(), high, &in, b)
	if err != nil || v == nil || v.ViewDigest != out.ViewDigest || !slices.Equal(v.Live, out.Live) {
		t.Fatal(v, err)
	}
	m1, b1, o1 := registry.counts()
	if o1 != o0 {
		t.Fatal("non-read request")
	}
	t.Logf("4096 layer local budget still rejects root; separately budgeted 8192 local read only: manifest GET%d blob GET%d (%d/%d bytes)", m1-m0, b1-b0, registry.manifestBytes-mb0, registry.blobBytes-bb0)
	var bm, bb, bmb, bbb int
	fresh, err := nexttrust.CheckCandidateBootstrapFlatFreshForTest(t.Context(), high, &in, b, func() { bm, bb, _ = registry.counts(); bmb, bbb = registry.manifestBytes, registry.blobBytes })
	if err != nil || fresh == nil || fresh.View != out.ViewDigest || fresh.RosterBootstrapPages != 0 {
		t.Fatal(fresh, err)
	}
	fm, fb, _ := registry.counts()
	t.Logf("flat fresh selected replay GET%d/%d (%d/%d bytes); verified prior emergency pages not repeated", fm-bm, fb-bb, registry.manifestBytes-bmb, registry.blobBytes-bbb)
	bytes := 0
	for _, raw := range f.bundles[2].Objects {
		bytes += len(raw)
	}
	t.Logf("1000 people / 3000 distinct actual device cards, initial control objects%d bytes%d, selected reader HPKE%d roster bootstrap%d role%d path pages%d, same-person 3 identities exact replay", len(f.bundles[2].Objects), bytes, out.ReaderHPKEOpens, out.BootstrapRosterPages, out.RoleRosterPages, out.IndexedPathPageLoads)

	// Admit a fourth device of the selected person using specifically the
	// third prior device's approval, independently reopen every old
	// identity of that person and the actual new Join recipient.
	existing := members[420]
	existing.device = members[420].extra[1].device
	existing.pair = members[420].extra[1].pair
	more := []nexttrust.CandidateTreeEditRecipientForTest{treeEditRecipient(&members[420]), {Device: members[420].extra[0].device.id, Identity: members[420].extra[0].pair.Identity}}
	checkActualSamePersonAdmission(t, f, members, &existing, members[420].extra[1].approval, more, 6, b)
	checkBootstrapShards(t, f, members, &in, b, out)
}
