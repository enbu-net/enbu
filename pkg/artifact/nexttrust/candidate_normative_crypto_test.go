package nexttrust

import (
	"bytes"
	"crypto/hpke"
	"encoding/hex"
	"errors"
	"testing"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/internal/nextcandidate"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
)

func normCryptoBytes(t *testing.T, s string) []byte {
	t.Helper()
	out, err := hex.DecodeString(s)
	if err != nil {
		t.Fatal(err)
	}
	return out
}
func TestNormativeCryptoIndependentVectors(t *testing.T) {
	t.Parallel()
	key := make([]byte, 32)
	for i := range key {
		key[i] = byte(i)
	}
	ws, scope := nextwire.WorkspaceID{1}, nextwire.ScopeID{2}
	plain := []byte("next AES-GCM vector\x00\xff")
	p := &nextwire.Pack{Kind: "enbu.pack", Version: 1, Workspace: ws, Scope: scope, Content: nextwire.Changes, Payload: normCryptoBytes(t, "000102030405060708090a0b2967ae6fe5a48748a006d4c6919f1d0ef7b9f5340f27c8e95ed34a126c0dee530f9d623ead")}
	got, err := candidateOpenPack(p, key, len(plain))
	if err != nil || !bytes.Equal(got, plain) {
		t.Fatal("independent AES-GCM vector", err)
	}
	if aad, err := candidatePackAAD(p); err != nil || hex.EncodeToString(aad) != "8569656e62752e7061636b0150010000000000000000000000000000005002000000000000000000000000000000676368616e676573" {
		t.Fatal("AAD bytes", err)
	}
	page, err := candidateOpenPageKey(key, ws, scope, 7, nextwire.ObjectID{3}, normCryptoBytes(t, "000102030405060708090a0b6723f438e1c0e43ca568bda09dc45642b3e7b507c44e694b005edfbe21543e8df2a5b90397516ccf02157b562404634a"))
	if err != nil || !bytes.Equal(page, normCryptoBytes(t, "202122232425262728292a2b2c2d2e2f303132333435363738393a3b3c3d3e3f")) {
		t.Fatal("independent page box", err)
	}
	scopeKey, err := candidateScopeKey(key, ws, scope, 7)
	if err != nil || hex.EncodeToString(scopeKey) != "6b0f5499d2836ad3e26485bc2077c3930f14ba0d20fee2f232b31e9717883c7c" {
		t.Fatal("independent scope KDF", err)
	}
	for _, wrong := range []struct {
		ws    nextwire.WorkspaceID
		scope nextwire.ScopeID
		gen   uint64
		page  nextwire.ObjectID
	}{{nextwire.WorkspaceID{4}, scope, 7, nextwire.ObjectID{3}}, {ws, nextwire.ScopeID{4}, 7, nextwire.ObjectID{3}}, {ws, scope, 8, nextwire.ObjectID{3}}, {ws, scope, 7, nextwire.ObjectID{4}}} {
		if v, e := candidateOpenPageKey(key, wrong.ws, wrong.scope, wrong.gen, wrong.page, normCryptoBytes(t, "000102030405060708090a0b6723f438e1c0e43ca568bda09dc45642b3e7b507c44e694b005edfbe21543e8df2a5b90397516ccf02157b562404634a")); v != nil || e == nil {
			t.Fatal("changed page AAD accepted", wrong, e)
		}
	}
}
func TestNormativeCryptoActualAuthorReader(t *testing.T) {
	t.Parallel()
	key := bytes.Repeat([]byte{7}, 32)
	plain := []byte("synthetic exact material")
	ws, scope := nextwire.WorkspaceID{1}, nextwire.ScopeID{2}
	for _, kind := range []nextwire.ContentKind{nextwire.Snapshot, nextwire.Coverage, nextwire.Deletions, nextwire.Changes, nextwire.Material, nextwire.HistoryIndex, nextwire.HistoryPage, nextwire.RosterIndex, nextwire.RosterPage} {
		raw, id, err := nextcandidate.SealPack(ws, scope, kind, key, plain, len(plain), 4096)
		if err != nil {
			t.Fatal(kind, err)
		}
		p, gotID, err := nextwire.DecodePack(raw, 4096)
		if err != nil || gotID != id || len(p.Payload) != len(plain)+28 {
			t.Fatal(kind, err)
		}
		v, err := candidateOpenPack(p, key, len(plain))
		if err != nil || !bytes.Equal(v, plain) {
			t.Fatal(kind, err)
		}
		if v, e := candidateOpenPack(p, key, len(plain)-1); v != nil || !errors.Is(e, nextwire.ErrPayloadBudget) {
			t.Fatal("budget", kind, e)
		}
		if v, e := candidateOpenPack(p, key[:16], len(plain)); v != nil || !errors.Is(e, artifact.ErrInvalid) {
			t.Fatal("AES128 key accepted", kind, e)
		}
		wrongKey := bytes.Clone(key)
		wrongKey[0] ^= 1
		if v, e := candidateOpenPack(p, wrongKey, len(plain)); v != nil || e == nil {
			t.Fatal("wrong key accepted", kind, e)
		}
		for _, mutate := range []func(*nextwire.Pack){func(q *nextwire.Pack) { q.Kind = "other" }, func(q *nextwire.Pack) { q.Version++ }, func(q *nextwire.Pack) { q.Workspace[0] ^= 1 }, func(q *nextwire.Pack) { q.Scope[0] ^= 1 }, func(q *nextwire.Pack) {
			if q.Content == nextwire.Changes {
				q.Content = nextwire.Snapshot
			} else {
				q.Content = nextwire.Changes
			}
		}, func(q *nextwire.Pack) { q.Payload[0] ^= 1 }, func(q *nextwire.Pack) { q.Payload[len(q.Payload)-1] ^= 1 }, func(q *nextwire.Pack) { q.Payload = q.Payload[:27] }} {
			q := *p
			q.Payload = bytes.Clone(p.Payload)
			mutate(&q)
			if v, e := candidateOpenPack(&q, key, len(plain)); v != nil || e == nil {
				t.Fatal("mutated pack accepted", kind, e)
			}
		}
		raw2, _, err := nextcandidate.SealPack(ws, scope, kind, key, plain, len(plain), 4096)
		if err != nil || bytes.Equal(raw2, raw) {
			t.Fatal("author reused nonce", kind, err)
		}
	}
	for _, kind := range []nextwire.ContentKind{nextwire.SeatIndex, nextwire.SeatPage, nextwire.TreeRoot, nextwire.TreeNode, nextwire.TreeLeaf, nextwire.PathIndex, nextwire.PathPage} {
		if raw, _, err := nextcandidate.SealPack(ws, scope, kind, key, plain, len(plain), 4096); raw != nil || err == nil {
			t.Fatal("encrypted plaintext kind", kind, err)
		}
	}
}

func TestNormativeHPKESuiteAndCoordinates(t *testing.T) {
	t.Parallel()
	ws, scope := nextwire.WorkspaceID{1}, nextwire.ScopeID{2}
	info := normCryptoBytes(t, "656e62752e747265652e763101000000000000000000000000000000020000000000000000000000000000000000000000000007000000000000000300000000000000020000000000000001")
	if !bytes.Equal(info, candidateHPKEInfo(ws, scope, 7, 3, 2, 1)) {
		t.Fatal("HPKE info differs from independent byte layout")
	}
	secret := bytes.Repeat([]byte{7}, 32)
	parent := bytes.Repeat([]byte{8}, 32)
	priv, err := hpke.MLKEM768X25519().DeriveKeyPair(secret)
	if err != nil {
		t.Fatal(err)
	}
	trust := &candidateInitialTrust{anchor: &AnchorProof{body: &nextwire.Anchor{Workspace: ws, Scope: scope}}}
	enc, sender, err := hpke.NewSender(priv.PublicKey(), hpke.HKDFSHA256(), hpke.AES256GCM(), info)
	if err != nil {
		t.Fatal(err)
	}
	ct, err := sender.Seal(nil, parent)
	if err != nil {
		t.Fatal(err)
	}
	seal := candidateChildSeal{Slot: 1, Enc: enc, CT: ct}
	step := candidateTreeStep{seal: &seal, generation: 7, level: 3, index: 2}
	if got, err := candidateOpenParent(trust, &step, secret, priv.PublicKey().Bytes()); err != nil || !bytes.Equal(got, parent) {
		t.Fatal("normative suite", err)
	}
	wrong := step
	wrong.generation++
	if got, err := candidateOpenParent(trust, &wrong, secret, priv.PublicKey().Bytes()); got != nil || err == nil {
		t.Fatal("wrong HPKE generation", err)
	}
	wrong = step
	wrong.index++
	if got, err := candidateOpenParent(trust, &wrong, secret, priv.PublicKey().Bytes()); got != nil || err == nil {
		t.Fatal("wrong HPKE index", err)
	}
	// Exercise prior suite only as an explicit negative synthetic fixture.
	enc, sender, err = hpke.NewSender(priv.PublicKey(), hpke.HKDFSHA384(), hpke.AES256GCM(), info)
	if err != nil {
		t.Fatal(err)
	}
	ct, err = sender.Seal(nil, parent)
	if err != nil {
		t.Fatal(err)
	}
	old := candidateChildSeal{Slot: 1, Enc: enc, CT: ct}
	wrong = step
	wrong.seal = &old
	if got, err := candidateOpenParent(trust, &wrong, secret, priv.PublicKey().Bytes()); got != nil || err == nil {
		t.Fatal("old suite accepted", err)
	}
}
