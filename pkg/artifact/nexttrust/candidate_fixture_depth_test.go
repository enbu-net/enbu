package nexttrust_test

import (
	"bytes"
	"crypto/hpke"
	"encoding/binary"
	"errors"
	"fmt"
	"testing"

	"github.com/enbu-net/enbu/pkg/age"
	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/nexttrust"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
)

func deepSeal(t *testing.T, r *nexttrust.RootProof, scope nextwire.ScopeID, key hpke.PublicKey, child nextwire.ObjectID, secret []byte, level, index, slot uint64) []any {
	t.Helper()
	ws := r.Workspace()
	info := append([]byte("enbu.tree.v1"), ws[:]...)
	info = append(info, scope[:]...)
	for _, n := range []uint64{1, level, index, slot} {
		info = binary.BigEndian.AppendUint64(info, n)
	}
	enc, sender, err := hpke.NewSender(key, hpke.HKDFSHA256(), hpke.AES256GCM(), info)
	if err != nil {
		t.Fatal(err)
	}
	ct, err := sender.Seal(nil, secret)
	if err != nil {
		t.Fatal(err)
	}
	return []any{slot, child, enc, ct}
}

func deepFixtureTree(t *testing.T, r *nexttrust.RootProof, scope nextwire.ScopeID, members []fixtureMember, rootSecret []byte, opt multiFixtureOptions) ([][]byte, nextwire.ObjectID, nextwire.ObjectID) {
	t.Helper()
	authority := members[0].device.id
	objects := [][]byte{}
	seals := []any{}
	refs := make(map[fixtureNodePosition]nextwire.ObjectID)
	for i := range members {
		m := &members[i]
		seed := bytes.Repeat([]byte{byte(80 + i)}, 32)
		childKey, err := hpke.MLKEM768X25519().DeriveKeyPair(seed)
		if err != nil {
			t.Fatal(err)
		}
		wrap, err := age.EncryptForPublicKeys(seed, []string{m.device.card.Recipient})
		if err != nil {
			t.Fatal(err)
		}
		leaf, childID := fixturePack(t, r, scope, nextwire.TreeLeaf, fixtureEncode(t, []any{m.slot, m.person, childKey.PublicKey().Bytes(), []any{[]any{m.device.id, wrap}}, authority}))
		objects = append(objects, leaf)
		for level := uint64(1); level < opt.depth; level++ {
			secret := bytes.Repeat([]byte{byte(100 + int(level)*3 + i)}, 32)
			index := m.slot >> (2 * level)
			slot := (m.slot >> (2 * (level - 1))) & 3
			seal := deepSeal(t, r, scope, childKey.PublicKey(), childID, secret, level, index, slot)
			parentKey, err := hpke.MLKEM768X25519().DeriveKeyPair(secret)
			if err != nil {
				t.Fatal(err)
			}
			pub := bytes.Clone(parentKey.PublicKey().Bytes())
			bodyLevel, bodyIndex := level, index
			if i == 1 && level == 1 {
				if opt.wrongTreeKey {
					pub[0] ^= 1
				}
				if opt.wrongTreeLink {
					bodyIndex++
				}
				if opt.wrongTreeDepth {
					bodyLevel++
				}
			}
			node, id := fixturePack(t, r, scope, nextwire.TreeNode, fixtureEncode(t, []any{uint64(1), bodyLevel, bodyIndex, pub, []any{seal}, authority}))
			if i != 1 || level != 1 || !opt.omitTreeNode {
				objects = append(objects, node)
			}
			refID := id
			if i == 1 && level == 1 && opt.wrongHint {
				alternate, alternateID := fixturePack(t, r, scope, nextwire.TreeNode, fixtureEncode(t, []any{uint64(0), bodyLevel, bodyIndex, pub, []any{seal}, authority}))
				objects = append(objects, alternate)
				refID = alternateID
			}
			if i != 1 || level != 1 || !opt.missingHint {
				refs[fixtureNodePosition{opt.depth - level, index}] = refID
			}
			childID = id
			childKey = parentKey
		}
		slot := m.slot >> (2 * (opt.depth - 1))
		if i == 1 && opt.duplicateTreeSlot {
			slot = 0
		}
		seals = append(seals, deepSeal(t, r, scope, childKey.PublicKey(), childID, rootSecret, opt.depth, 0, slot))
	}
	// Reverse sibling order proves selecting by slot, never by array offset.
	seals[0], seals[len(seals)-1] = seals[len(seals)-1], seals[0]
	root, id := fixturePack(t, r, scope, nextwire.TreeRoot, fixtureEncode(t, []any{uint64(1), opt.depth, seals, authority}))
	if opt.indexed || opt.positional {
		pathObjects, pathID := fixtureSparsePaths(t, r, scope, members, id, refs, opt)
		return append(append(objects, root), pathObjects...), id, pathID
	}
	// The direct traversal is an explicitly separate mode.
	path, pathID := fixturePack(t, r, scope, nextwire.PathIndex, fixtureEncode(t, []any{[]any{}, []any{}}))
	return append(objects, root, path), id, pathID
}

func TestCandidateDeepAuthenticatedPathOpens(t *testing.T) {
	t.Parallel()
	for _, depth := range []uint64{2, 3, 5} {
		t.Run(fmt.Sprint(depth), func(t *testing.T) {
			t.Parallel()
			f := buildMultiFixture(t, multiFixtureOptions{depth: depth})
			out, err := nexttrust.RunCandidateFixtureReplay(t.Context(), f.reader, &f.in, candidateBudget)
			if err != nil || out == nil || len(out.Applied) != 2 || out.ReaderHPKEOpens != int(depth) || out.RoleTreeObjects != 2*int(depth) || out.RoleRosterPages != 2 {
				t.Fatal(out, err)
			}
		})
	}
}
func TestCandidateDeepPathRejectsWrongParentAndBudget(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name string
		opt  multiFixtureOptions
		want error
	}{
		{"parent public key", multiFixtureOptions{depth: 3, wrongTreeKey: true}, artifact.ErrAuthority},
		{"parent node index", multiFixtureOptions{depth: 3, wrongTreeLink: true}, nexttrust.ErrLink},
		{"parent node level", multiFixtureOptions{depth: 3, wrongTreeDepth: true}, nexttrust.ErrLink},
		{"missing referenced node", multiFixtureOptions{depth: 3, omitTreeNode: true}, nexttrust.ErrFixtureObjectMissing},
		{"duplicate root slot", multiFixtureOptions{depth: 3, duplicateTreeSlot: true}, artifact.ErrInvalid},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			f := buildMultiFixture(t, c.opt)
			out, err := nexttrust.RunCandidateFixtureReplay(t.Context(), f.reader, &f.in, candidateBudget)
			if out != nil || !errors.Is(err, c.want) {
				t.Fatal(out, err)
			}
		})
	}
	f := buildMultiFixture(t, multiFixtureOptions{depth: 3})
	b := candidateBudget
	b.MaxTreeDepth = 2
	if out, err := nexttrust.RunCandidateFixtureReplay(t.Context(), f.reader, &f.in, b); out != nil || !errors.Is(err, nextwire.ErrPayloadBudget) {
		t.Fatal(out, err)
	}
}
