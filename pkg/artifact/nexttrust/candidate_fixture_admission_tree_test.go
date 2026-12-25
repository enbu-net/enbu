package nexttrust_test

import (
	"bytes"
	"crypto/hpke"
	"encoding/binary"
	"testing"

	"github.com/enbu-net/enbu/pkg/age"
	"github.com/enbu-net/enbu/pkg/artifact/nexttrust"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
)

type admissionLeaf struct {
	object []byte
	id     nextwire.ObjectID
	public hpke.PublicKey
}
type admissionTreeFixture struct {
	objects     [][]byte
	leaves      map[uint64]admissionLeaf
	tree, paths nextwire.ObjectID
}

func admissionTree(t *testing.T, r *nexttrust.RootProof, scope nextwire.ScopeID, members []fixtureMember, gen uint64, secret []byte, previous map[uint64]admissionLeaf) admissionTreeFixture {
	t.Helper()
	authority := members[0].device.id
	out := admissionTreeFixture{leaves: make(map[uint64]admissionLeaf, len(members))}
	seals := []any{}
	for i := range members {
		m := &members[i]
		leaf, ok := previous[m.slot]
		if !ok {
			leaf = admissionNewLeaf(t, r, scope, authority, m)
		}
		out.leaves[m.slot] = leaf
		out.objects = append(out.objects, leaf.object)
		ws := r.Workspace()
		info := append([]byte("enbu.tree.v1"), ws[:]...)
		info = append(info, scope[:]...)
		for _, n := range []uint64{gen, 1, 0, m.slot} {
			info = binary.BigEndian.AppendUint64(info, n)
		}
		enc, sender, err := hpke.NewSender(leaf.public, hpke.HKDFSHA384(), hpke.AES256GCM(), info)
		if err != nil {
			t.Fatal(err)
		}
		ct, err := sender.Seal(nil, secret)
		if err != nil {
			t.Fatal(err)
		}
		seals = append(seals, []any{m.slot, leaf.id, enc, ct})
	}
	root, rootID := fixturePack(t, r, scope, nextwire.TreeRoot, fixtureEncode(t, []any{gen, uint64(1), seals, authority}))
	path, pathID := fixturePack(t, r, scope, nextwire.PathIndex, fixtureEncode(t, []any{[]any{}, []any{}}))
	out.objects = append(out.objects, root, path)
	out.tree = rootID
	out.paths = pathID
	return out
}
func admissionNewLeaf(t *testing.T, r *nexttrust.RootProof, scope nextwire.ScopeID, authority nextwire.DeviceID, m *fixtureMember) admissionLeaf {
	t.Helper()
	seed := bytes.Repeat([]byte{byte(80 + m.slot)}, 32)
	priv, err := hpke.MLKEM768X25519().DeriveKeyPair(seed)
	if err != nil {
		t.Fatal(err)
	}
	wrap, err := age.EncryptForPublicKeys(seed, []string{m.device.card.Recipient})
	if err != nil {
		t.Fatal(err)
	}
	raw, id := fixturePack(t, r, scope, nextwire.TreeLeaf, fixtureEncode(t, []any{m.slot, m.person, priv.PublicKey().Bytes(), []any{[]any{m.device.id, wrap}}, authority}))
	return admissionLeaf{object: raw, id: id, public: priv.PublicKey()}
}

type admissionPage struct {
	raw, plain, key []byte
	id              nextwire.ObjectID
	first           nextwire.PersonID
}
type admissionRosterFixture struct {
	objects    [][]byte
	pages      []admissionPage
	index      nextwire.ObjectID
	membership nextwire.MembershipDigest
}

func admissionRoster(t *testing.T, r *nexttrust.RootProof, scope nextwire.ScopeID, gen uint64, dataKey []byte, people [][]nextwire.RosterPerson, previous []admissionPage, opt admissionOptions) admissionRosterFixture {
	t.Helper()
	out := admissionRosterFixture{}
	refs := []nextwire.RosterRef{}
	plains := [][]byte{}
	ws := r.Workspace()
	wrapContext := append([]byte{}, ws[:]...)
	wrapContext = append(wrapContext, scope[:]...)
	wrapContext = binary.BigEndian.AppendUint64(wrapContext, gen)
	wrapKey := fixtureKey(t, dataKey, append([]byte("enbu.roster.wrap.xchacha.v1"), wrapContext...))
	for i, p := range people {
		plain, err := nextwire.EncodeRosterPage(p, limit)
		if err != nil {
			t.Fatal(err)
		}
		var page admissionPage
		if i < len(previous) && bytes.Equal(previous[i].plain, plain) && !opt.changeOtherPage {
			page = previous[i]
		} else {
			marker := byte(30 + i)
			if len(previous) > 0 {
				marker += byte(10 + gen*3)
			}
			key := bytes.Repeat([]byte{marker}, 32)
			if i == 0 && len(previous) > 0 && opt.reuseChangedPageKey {
				key = previous[i].key
			}
			raw, id := fixtureSealedPack(t, r, scope, nextwire.RosterPage, key, plain, marker)
			page = admissionPage{raw: raw, plain: plain, key: key, id: id, first: p[0].ID}
		}
		aad := append([]byte("enbu.roster.v1"), wrapContext...)
		aad = append(aad, page.id[:]...)
		key := page.key
		if len(previous) > 0 && i == 1 && opt.badUnchangedPageWrap {
			key = bytes.Repeat([]byte{99}, 32)
		}
		nonce := byte(50 + i)
		if len(previous) > 0 {
			nonce += byte(10 + gen*3)
		}
		wrap := fixtureXSeal(t, wrapKey, aad, key, nonce)
		refs = append(refs, nextwire.RosterRef{First: page.first, Page: page.id, Key: wrap})
		out.pages = append(out.pages, page)
		out.objects = append(out.objects, page.raw)
		plains = append(plains, page.plain)
	}
	digest, err := nextwire.IndexedRosterCommitment(refs, plains, limit, limit)
	if err != nil {
		t.Fatal(err)
	}
	indexPlain, err := nextwire.EncodeRosterIndex(refs, limit)
	if err != nil {
		t.Fatal(err)
	}
	nonce := byte(70)
	if len(previous) > 0 {
		nonce += byte(gen)
	}
	index, id := fixtureSealedPack(t, r, scope, nextwire.RosterIndex, dataKey, indexPlain, nonce)
	out.objects = append(out.objects, index)
	out.index = id
	out.membership = digest
	return out
}
