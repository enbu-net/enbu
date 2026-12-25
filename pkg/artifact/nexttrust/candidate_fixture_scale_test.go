package nexttrust_test

import (
	"crypto/hpke"
	"crypto/sha256"
	"encoding/binary"
	"sort"
	"testing"

	"github.com/enbu-net/enbu/pkg/age"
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
		leaf, id := fixturePack(t, r, scope, nextwire.TreeLeaf, fixtureEncode(t, []any{m.slot, m.person, priv.PublicKey().Bytes(), []any{[]any{m.device.id, wrap}}, authority}))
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
