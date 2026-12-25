package nextwire

import (
	"bytes"
	"crypto/sha512"
	"slices"
	"testing"

	"github.com/enbu-net/enbu/pkg/artifact"
)

func TestRootFixture(t *testing.T) {
	t.Parallel()
	wire := fixture(t, "root-body.cbor")
	r, id, err := DecodeRootBody(wire, limit)
	if err != nil {
		t.Fatal(err)
	}
	if r.Number != 0 || r.Threshold != 1 || r.Workspace != nil || r.Previous != nil || len(r.Signers) != 2 ||
		r.Signers[0].Recovery || !r.Signers[1].Recovery || r.Signers[1].Scopes != nil ||
		r.Grants == nil || len(r.Grants) != 0 {
		t.Fatal("unexpected Root shape")
	}
	checkDigest(t, id[:], "527c13329ae7e6727df06025ae7c6db54fafa8c955f8190a20c6f3356ae5e4cbf433b48590c57d19ec62eb6f61c01f1e")
	again, againID, err := EncodeRootBody(r, limit)
	if err != nil || !bytes.Equal(wire, again) || againID != id {
		t.Fatal("Root vector did not round trip", err)
	}
	// Null recovery scopes mean all scopes; an empty array means none.
	r.Signers[1].Scopes = []ScopeID{}
	empty, emptyID, err := EncodeRootBody(r, limit)
	if err != nil || emptyID == id {
		t.Fatal(err)
	}
	got, _, err := DecodeRootBody(empty, limit)
	if err != nil || got.Signers[1].Scopes == nil || len(got.Signers[1].Scopes) != 0 {
		t.Fatal("empty scopes lost", err)
	}
}

func TestRootInvalidShapes(t *testing.T) {
	t.Parallel()
	wire := fixture(t, "root-body.cbor")
	root, _, err := DecodeRootBody(wire, limit)
	if err != nil {
		t.Fatal(err)
	}
	var shape rootWire
	if err := artifact.DecodeBounded(wire, &shape, limit); err != nil {
		t.Fatal(err)
	}
	var cases = map[string]func(*Root){
		"zero threshold":            func(r *Root) { r.Threshold = 0 },
		"recovery counted as admin": func(r *Root) { r.Threshold = 2 },
		"duplicate signer":          func(r *Root) { r.Signers = append(r.Signers, r.Signers[0]) },
		"genesis workspace":         func(r *Root) { r.Workspace = &WorkspaceID{} },
		"genesis grants":            func(r *Root) { r.Grants = []RecordRef{{}} },
		"non-genesis no previous":   func(r *Root) { r.Number = 1; r.Workspace = &WorkspaceID{} },
		"null grants":               func(r *Root) { r.Grants = nil },
		"device scopes":             func(r *Root) { r.Signers[0].Scopes = []ScopeID{} },
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			r := *root
			r.Signers = slices.Clone(root.Signers)
			mutate(&r)
			if _, _, err := EncodeRootBody(&r, limit); err == nil {
				t.Fatal("encoded invalid Root")
			}
		})
	}
	// Decode checks, not just the local encoder.
	shape.Threshold = 2
	if _, _, err := DecodeRootBody(encoded(t, &shape), limit); err == nil {
		t.Fatal("decoder counted recovery toward device threshold")
	}
	shape.Threshold = 1
	shape.Signers[0] = encoded(t, &deviceSignerWire{Card: root.Signers[0].Card, Recovery: true})
	if _, _, err := DecodeRootBody(encoded(t, &shape), limit); err == nil {
		t.Fatal("decoded 2-field recovery variant")
	}
	// Noncanonical nested RawMessage must not survive the outer canonical test.
	signer, err := encodeRootSigner(&root.Signers[0], limit)
	if err != nil || signer[0] != 0x82 {
		t.Fatal(err)
	}
	p := bytes.Index(wire, signer)
	if p < 0 {
		t.Fatal("signer not found")
	}
	bad := append(slices.Clone(wire[:p]), 0x98, 0x02)
	bad = append(bad, wire[p+1:]...)
	if _, _, err := DecodeRootBody(bad, limit); err == nil {
		t.Fatal("accepted noncanonical inner signer")
	}
}

func TestGrantFixture(t *testing.T) {
	t.Parallel()
	wire := fixture(t, "grant-body.cbor")
	g, id, err := DecodeGrantBody(wire, limit)
	if err != nil || g.Base == nil || g.Membership != nil {
		t.Fatal(g, err)
	}
	checkDigest(t, id[:], "bdb884eff6fe1d6a6086782ebbd36befd34617a79924f386bb38572201c0c952ca71f05fe4bd9b5844b4398abff94079")
	again, againID, err := EncodeGrantBody(g, limit)
	if err != nil || !bytes.Equal(wire, again) || againID != id {
		t.Fatal("Grant vector did not round trip", err)
	}
	g.Membership = &MembershipDigest{1}
	if _, _, err := EncodeGrantBody(g, limit); err == nil {
		t.Fatal("normal grant with emergency membership")
	}
	if _, _, err := DecodeGrantBody(encoded(t, g), limit); err == nil {
		t.Fatal("decoder accepted mixed emergency/normal grant")
	}
	g.Base = nil
	emergency, _, err := EncodeGrantBody(g, limit)
	if err != nil {
		t.Fatal(err)
	}
	if decoded, _, err := DecodeGrantBody(emergency, limit); err != nil || decoded.Membership == nil || decoded.Base != nil {
		t.Fatal(decoded, err)
	}
	g.Membership = nil
	if _, _, err := EncodeGrantBody(g, limit); err == nil {
		t.Fatal("missing emergency membership")
	}
}

func TestAnchorFixture(t *testing.T) {
	t.Parallel()
	wire := fixture(t, "anchor-body.cbor")
	a, id, err := DecodeAnchorBody(wire, limit)
	if err != nil || a.Seq != 3 || len(a.Keys.Skips) != 2 || a.Previous == nil || len(a.Keys.Recovery) != 1 {
		t.Fatal(a, err)
	}
	checkDigest(t, id[:], "b78f53e9be6c6249e62574090a14305012ca5281754cadf0be47f3411a8da353ef9a9a975dad6d88a8eadbf037a5a703")
	again, againID, err := EncodeAnchorBody(a, limit)
	if err != nil || !bytes.Equal(wire, again) || againID != id {
		t.Fatal("Anchor vector did not round trip", err)
	}
	var cases = map[string]func(*Anchor){
		"short skip":       func(a *Anchor) { a.Keys.Skips = a.Keys.Skips[:1] },
		"wrong first skip": func(a *Anchor) { a.Keys.Skips[0] = RecordRef{} },
		"missing previous": func(a *Anchor) { a.Previous = nil },
		"nil recovery":     func(a *Anchor) { a.Keys.Recovery = nil },
		"duplicate seal":   func(a *Anchor) { a.Keys.Recovery = append(a.Keys.Recovery, a.Keys.Recovery[0]) },
		"empty seal":       func(a *Anchor) { a.Keys.Recovery[0].Enc = nil },
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			other := *a
			other.Keys.Skips = slices.Clone(a.Keys.Skips)
			other.Keys.Recovery = slices.Clone(a.Keys.Recovery)
			mutate(&other)
			if _, _, err := EncodeAnchorBody(&other, limit); err == nil {
				t.Fatal("encoded invalid Anchor")
			}
			if _, _, err := DecodeAnchorBody(encoded(t, &other), limit); err == nil {
				t.Fatal("decoded invalid Anchor")
			}
		})
	}
	first := *a
	first.Seq = 0
	first.Keys.Skips = []RecordRef{}
	firstWire, firstID, err := EncodeAnchorBody(&first, limit)
	if err != nil {
		t.Fatal(err)
	}
	// seq=0 may carry a previous cross-term Anchor; the codec does not
	// verify that the reference really belongs to another term.
	if decoded, decodedID, err := DecodeAnchorBody(firstWire, limit); err != nil || decodedID != firstID || decoded.Previous == nil {
		t.Fatal(decoded, err)
	}
}

func TestTrustVectorConstruction(t *testing.T) {
	t.Parallel()
	d := func(x byte) []byte { return directBstr(bytes.Repeat([]byte{x}, 48)) }
	id := func(x byte) []byte { return directBstr(bytes.Repeat([]byte{x}, 16)) }
	ref := func(a, b byte) []byte { return directArray(d(a), d(b)) }
	card := func(key byte, recipient string) []byte {
		return directArray(directText("enbu.device-card"), []byte{1},
			directArray(directText("enbu.sign.v1"), directBstr([]byte{key})), directText(recipient))
	}
	null := []byte{0xf6}
	one := []byte{1}
	device := directArray(card(1, "age1pq1placeholder1"), []byte{0xf4})
	recovery := directArray(card(2, "age1pq1placeholder2"), []byte{0xf5}, null)
	root := directArray(directText("enbu.root"), one, []byte{0}, null, null, one, directArray(device, recovery), id(0x22), null, directArray())
	rootRef := ref(0x31, 0x32)
	prev := ref(0x41, 0x42)
	grant := directArray(directText("enbu.grant"), one, id(0x11), id(0x22), rootRef, null, []byte{2}, d(0x55), prev, null)
	seals := directArray(directArray(d(0x56), directBstr([]byte{1}), directBstr([]byte{2})))
	keys := directArray(rootRef, seals, d(0x71), d(0x72), d(0x73), d(0x74), []byte{7}, directArray(prev, ref(0x43, 0x44)))
	anchor := directArray(directText("enbu.anchor"), one, id(0x11), id(0x22), ref(0x35, 0x36), []byte{3}, prev, null, d(0x61), d(0x62), d(0x63), d(0x64), null, keys)
	for name, got := range map[string][]byte{"root-body.cbor": root, "grant-body.cbor": grant, "anchor-body.cbor": anchor} {
		want := fixture(t, name)
		if !bytes.Equal(got, want) || sha512.Sum384(got) != sha512.Sum384(want) {
			t.Fatal("independent vector mismatch", name)
		}
	}
}
