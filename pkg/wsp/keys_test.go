package wsp

import (
	"bytes"
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/enbu-net/enbu/pkg/signing"
	"github.com/enbu-net/enbu/pkg/storage"
	digest "github.com/opencontainers/go-digest"
)

func (f stateFixture) keys(author actor, parents ...digest.Digest) Keys {
	readers := []signing.DeviceID{f.alice.p.ID, f.bob.p.ID}
	slices.Sort(readers)
	return Keys{Workspace: testWorkspace, Resource: testResource, Parents: parents, Control: f.headHash, Readers: readers,
		Payload: digest.SHA384.FromString("payload"), KeyCommit: KeyCommitment(bytes.Repeat([]byte{0}, KeySize)), Author: author.p.ID}
}

// publishKeys publishes a bundle whose payload chains the given parent keys
// under key.
func (f stateFixture) publishKeys(t *testing.T, by actor, key []byte, parents map[digest.Digest][]byte) *VerifiedKeys {
	t.Helper()
	var payload KeysPayload
	payload.Wrapped = [][]byte{[]byte("wrapped for one reader"), []byte("wrapped for the other")}
	var refs []digest.Digest
	for d, pk := range parents {
		sealed, err := SealParent(key, pk, d, bytes.Repeat([]byte{1}, NonceSize))
		if err != nil {
			t.Fatal(err)
		}
		payload.Chain = append(payload.Chain, ChainedKey{Parent: d, Sealed: sealed})
		refs = append(refs, d)
	}
	data, err := EncodeKeysPayload(payload)
	if err != nil {
		t.Fatal(err)
	}
	k := f.keys(by, refs...)
	k.Payload = digest.SHA384.FromBytes(data)
	k.KeyCommit = KeyCommitment(key)
	blob, err := SignKeys(k, by.signer)
	if err != nil {
		t.Fatal(err)
	}
	rev := digest.SHA384.FromBytes(blob)
	if err := f.store.Publish(context.Background(), storage.Object{Kind: storage.KindKeys, Scope: k.Scope(), Rev: rev, Head: blob, Payload: data}); err != nil {
		t.Fatal(err)
	}
	got, err := VerifyKeys(f.view, testWorkspace, testResource, rev, blob)
	if err != nil {
		t.Fatal(err)
	}
	return got
}

func TestKeysRoundTrip(t *testing.T) {
	t.Parallel()
	f := newStateFixture(t)
	blob, err := SignKeys(f.keys(f.bob), f.bob.signer)
	if err != nil {
		t.Fatal(err)
	}
	rev := digest.SHA384.FromBytes(blob)
	got, err := VerifyKeys(f.view, testWorkspace, testResource, rev, blob)
	if err != nil {
		t.Fatal(err)
	}
	if got.Author != f.bob.p.ID || !got.Reads(f.alice.p.ID) || got.Reads("nobody") {
		t.Fatalf("unexpected keys: %+v", got)
	}
	if ws, res, err := KeysResource(blob); err != nil || ws != testWorkspace || res != testResource {
		t.Fatalf("resource: %s %s %v", ws, res, err)
	}
}

func TestKeysVerificationRejectsWhatCarriesNoAuthority(t *testing.T) {
	t.Parallel()
	f := newStateFixture(t)
	outsider := newActor(t, false)
	for name, tc := range map[string]struct {
		keys     Keys
		by       actor
		resource string
		signErr  bool
	}{
		"another resource":    {keys: f.keys(f.bob), by: f.bob, resource: "secrets/prod"},
		"non-principal":       {keys: func() Keys { k := f.keys(outsider); k.Readers = []signing.DeviceID{outsider.p.ID}; return k }(), by: outsider, resource: testResource},
		"unknown control":     {keys: func() Keys { k := f.keys(f.bob); k.Control = digest.SHA384.FromString("nope"); return k }(), by: f.bob, resource: testResource},
		"author not a reader": {keys: func() Keys { k := f.keys(f.bob); k.Readers = []signing.DeviceID{f.alice.p.ID}; return k }(), by: f.bob, signErr: true},
		"no readers":          {keys: func() Keys { k := f.keys(f.bob); k.Readers = nil; return k }(), by: f.bob, signErr: true},
		"no key commitment":   {keys: func() Keys { k := f.keys(f.bob); k.KeyCommit = nil; return k }(), by: f.bob, signErr: true},
		"signed by another":   {keys: f.keys(f.bob), by: f.alice, signErr: true},
		"extends no parent":   {keys: func() Keys { k := f.keys(f.bob); k.Extends = digest.SHA384.FromString("base"); return k }(), by: f.bob, signErr: true},
		"extends one of two": {keys: func() Keys {
			k := f.keys(f.bob, digest.SHA384.FromString("base"), digest.SHA384.FromString("other"))
			k.Extends = digest.SHA384.FromString("base")
			return k
		}(), by: f.bob, signErr: true},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			blob, err := SignKeys(tc.keys, tc.by.signer)
			if tc.signErr {
				if !errors.Is(err, ErrInvalid) {
					t.Fatalf("signed: %v", err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if _, err := VerifyKeys(f.view, testWorkspace, tc.resource, digest.SHA384.FromBytes(blob), blob); err == nil {
				t.Fatal("verified")
			}
		})
	}
	// A signature over other bytes does not verify.
	blob, _ := SignKeys(f.keys(f.bob), f.bob.signer)
	signed, _ := DecodeSigned(blob)
	other, _ := SignKeys(f.keys(f.bob, digest.SHA384.FromString("parent")), f.bob.signer)
	otherSigned, _ := DecodeSigned(other)
	forged, _ := Signed{Body: signed.Body, Signature: otherSigned.Signature}.Encode()
	if _, err := VerifyKeys(f.view, testWorkspace, testResource, digest.SHA384.FromBytes(forged), forged); !errors.Is(err, ErrInvalid) {
		t.Fatalf("forged signature: %v", err)
	}
}

// Each bundle carries the keys of its parents, so the newest key opens every
// key below it, and the heads are the bundles nothing chains.
func TestKeyChainAndHeads(t *testing.T) {
	t.Parallel()
	f := newStateFixture(t)
	ctx := context.Background()
	k1, k2, k3 := bytes.Repeat([]byte{1}, KeySize), bytes.Repeat([]byte{2}, KeySize), bytes.Repeat([]byte{3}, KeySize)
	first := f.publishKeys(t, f.alice, k1, nil)
	left := f.publishKeys(t, f.alice, k2, map[digest.Digest][]byte{first.Digest: k1})
	right := f.publishKeys(t, f.bob, k3, map[digest.Digest][]byte{first.Digest: k1})
	all, err := LoadKeys(ctx, f.store, f.view, testWorkspace, testResource)
	if err != nil || len(all) != 3 {
		t.Fatalf("load: %d %v", len(all), err)
	}
	heads := KeyHeads(all)
	if len(heads) != 2 || !slices.ContainsFunc(heads, func(k *VerifiedKeys) bool { return k.Digest == left.Digest }) ||
		!slices.ContainsFunc(heads, func(k *VerifiedKeys) bool { return k.Digest == right.Digest }) {
		t.Fatalf("heads: %v", heads)
	}
	p, err := ReadKeysPayload(ctx, f.store, right)
	if err != nil {
		t.Fatal(err)
	}
	got, err := OpenParent(k3, p.Chain[0])
	if err != nil || !bytes.Equal(got, k1) {
		t.Fatalf("chained key: %x %v", got, err)
	}
	if _, err := OpenParent(k2, p.Chain[0]); !errors.Is(err, ErrSealed) {
		t.Fatalf("another key opened the chain: %v", err)
	}
	// A sealed key moved under another parent does not open.
	moved := ChainedKey{Parent: left.Digest, Sealed: p.Chain[0].Sealed}
	if _, err := OpenParent(k3, moved); !errors.Is(err, ErrSealed) {
		t.Fatalf("chain entry opened for another parent: %v", err)
	}
}

func TestKeysPayloadMustMatchTheSignedBundle(t *testing.T) {
	t.Parallel()
	f := newStateFixture(t)
	ctx := context.Background()
	key := bytes.Repeat([]byte{1}, KeySize)
	first := f.publishKeys(t, f.alice, key, nil)
	k := f.keys(f.alice, first.Digest)
	// The payload chains nothing although the bundle names a parent.
	data, _ := EncodeKeysPayload(KeysPayload{Wrapped: [][]byte{[]byte("w"), []byte("w")}})
	k.Payload = digest.SHA384.FromBytes(data)
	blob, _ := SignKeys(k, f.alice.signer)
	rev := digest.SHA384.FromBytes(blob)
	if err := f.store.Publish(ctx, storage.Object{Kind: storage.KindKeys, Scope: k.Scope(), Rev: rev, Head: blob, Payload: data}); err != nil {
		t.Fatal(err)
	}
	vk, err := VerifyKeys(f.view, testWorkspace, testResource, rev, blob)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ReadKeysPayload(ctx, f.store, vk); !errors.Is(err, ErrInvalid) {
		t.Fatalf("payload without the parent key: %v", err)
	}
	// Bytes storage swapped in do not match the signed digest.
	vk.Payload = digest.SHA384.FromString("other")
	if _, err := ReadKeysPayload(ctx, f.store, vk); !errors.Is(err, storage.ErrCorrupt) {
		t.Fatalf("swapped payload: %v", err)
	}
}

// A payload holds one wrap per reader, in the bundle's order, and a reader
// finds its own by its place in Readers.
func TestKeysPayloadWrapsOncePerReader(t *testing.T) {
	t.Parallel()
	f := newStateFixture(t)
	ctx := context.Background()
	publish := func(wraps ...[]byte) *VerifiedKeys {
		t.Helper()
		k := f.keys(f.alice)
		data, err := EncodeKeysPayload(KeysPayload{Wrapped: wraps})
		if err != nil {
			t.Fatal(err)
		}
		k.Payload = digest.SHA384.FromBytes(data)
		blob, err := SignKeys(k, f.alice.signer)
		if err != nil {
			t.Fatal(err)
		}
		rev := digest.SHA384.FromBytes(blob)
		if err := f.store.Publish(ctx, storage.Object{Kind: storage.KindKeys, Scope: k.Scope(), Rev: rev, Head: blob, Payload: data}); err != nil {
			t.Fatal(err)
		}
		vk, err := VerifyKeys(f.view, testWorkspace, testResource, rev, blob)
		if err != nil {
			t.Fatal(err)
		}
		return vk
	}
	for _, wraps := range [][][]byte{nil, {[]byte("one")}, {[]byte("one"), []byte("two"), []byte("three")}} {
		if _, err := ReadKeysPayload(ctx, f.store, publish(wraps...)); !errors.Is(err, ErrInvalid) {
			t.Fatalf("%d wraps for 2 readers: %v", len(wraps), err)
		}
	}
	vk := publish([]byte("first"), []byte("second"))
	p, err := ReadKeysPayload(ctx, f.store, vk)
	if err != nil {
		t.Fatal(err)
	}
	for i, reader := range vk.Readers {
		if got, ok := p.WrappedFor(vk, reader); !ok || string(got) != [...]string{"first", "second"}[i] {
			t.Fatalf("wrap of reader %d: %q %v", i, got, ok)
		}
	}
	if _, ok := p.WrappedFor(vk, signing.DeviceID("stranger")); ok {
		t.Fatal("a device the bundle does not list has a wrap")
	}
}

// A bundle signed by a member who was removed since cannot be used for new
// revisions, even though its signature still verifies.
func TestRemovedAuthorsKeysAreNotCurrent(t *testing.T) {
	t.Parallel()
	f := newStateFixture(t)
	k := f.publishKeys(t, f.bob, bytes.Repeat([]byte{1}, KeySize), nil)
	head, _ := f.view.Head()
	if !KeysAuthorIsCurrent(f.view, head, k) {
		t.Fatal("a member's bundle is not current")
	}
	if _, err := UpdateControl(context.Background(), f.store, f.view, f.alice.signer, func(c *Control) error {
		keepOnly(c, f.alice.p)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	view := load(t, f.store, f.genesis)
	head, err := view.Head()
	if err != nil {
		t.Fatal(err)
	}
	if KeysAuthorIsCurrent(view, head, k) {
		t.Fatal("a removed member's bundle is current")
	}
	if _, err := VerifyKeys(view, testWorkspace, testResource, k.Digest, mustHead(t, f.store, k)); err != nil {
		t.Fatalf("a removed member's old bundle no longer verifies: %v", err)
	}
}

func mustHead(t *testing.T, store storage.Store, k *VerifiedKeys) []byte {
	t.Helper()
	blob, err := store.FetchHead(context.Background(), storage.KindKeys, k.Scope(), k.Digest)
	if err != nil {
		t.Fatal(err)
	}
	return blob
}

func TestSealBindsItsAssociatedData(t *testing.T) {
	t.Parallel()
	key := bytes.Repeat([]byte{7}, KeySize)
	nonce := bytes.Repeat([]byte{9}, NonceSize)
	sealed, err := Seal(key, []byte("secret"), StateAD("sha256:a"), nonce)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := Open(key, sealed, StateAD("sha256:a")); err != nil || string(got) != "secret" {
		t.Fatalf("open: %q %v", got, err)
	}
	if _, err := Open(key, sealed, StateAD("sha256:b")); !errors.Is(err, ErrSealed) {
		t.Fatalf("opened under another bundle: %v", err)
	}
	if _, err := Open(key, sealed[:10], StateAD("sha256:a")); !errors.Is(err, ErrSealed) {
		t.Fatalf("opened a short value: %v", err)
	}
	if _, err := Seal(key, nil, nil, nonce[:3]); err == nil {
		t.Fatal("sealed with a short nonce")
	}
	if _, err := Seal(key[:3], nil, nil, nonce); err == nil {
		t.Fatal("sealed with a short key")
	}
}

func TestKeyCommitmentNamesOneKey(t *testing.T) {
	t.Parallel()
	key := bytes.Repeat([]byte{4}, KeySize)
	k := Keys{KeyCommit: KeyCommitment(key)}
	if !k.Opens(key) || k.Opens(bytes.Repeat([]byte{5}, KeySize)) || k.Opens(key[:8]) {
		t.Fatal("the commitment does not name exactly its key")
	}
}

// An extension keeps its parent's key and wraps it for the devices it adds,
// so its author need not be among them, and its payload chains no key.
func TestKeyExtensionShape(t *testing.T) {
	t.Parallel()
	f := newStateFixture(t)
	ctx := context.Background()
	key := bytes.Repeat([]byte{1}, KeySize)
	base := f.publishKeys(t, f.alice, key, nil)
	publish := func(p KeysPayload) *VerifiedKeys {
		t.Helper()
		data, err := EncodeKeysPayload(p)
		if err != nil {
			t.Fatal(err)
		}
		k := f.keys(f.alice, base.Digest)
		k.Extends, k.Readers, k.KeyCommit, k.Payload = base.Digest, []signing.DeviceID{f.bob.p.ID}, KeyCommitment(key), digest.SHA384.FromBytes(data)
		blob, err := SignKeys(k, f.alice.signer)
		if err != nil {
			t.Fatal(err)
		}
		rev := digest.SHA384.FromBytes(blob)
		if err := f.store.Publish(ctx, storage.Object{Kind: storage.KindKeys, Scope: k.Scope(), Rev: rev, Head: blob, Payload: data}); err != nil {
			t.Fatal(err)
		}
		vk, err := VerifyKeys(f.view, testWorkspace, testResource, rev, blob)
		if err != nil {
			t.Fatal(err)
		}
		return vk
	}
	ext := publish(KeysPayload{Wrapped: [][]byte{[]byte("wrapped for bob")}})
	if ext.Reads(f.alice.p.ID) || !ext.Opens(key) {
		t.Fatalf("extension: %+v", ext.Keys)
	}
	if _, err := ReadKeysPayload(ctx, f.store, ext); err != nil {
		t.Fatal(err)
	}
	if heads := KeyHeads(map[digest.Digest]*VerifiedKeys{base.Digest: base, ext.Digest: ext}); len(heads) != 1 || heads[0].Digest != ext.Digest {
		t.Fatalf("the extension does not hide its base: %v", heads)
	}
	sealed, err := SealParent(key, key, base.Digest, bytes.Repeat([]byte{2}, NonceSize))
	if err != nil {
		t.Fatal(err)
	}
	chaining := publish(KeysPayload{Wrapped: [][]byte{[]byte("w")}, Chain: []ChainedKey{{Parent: base.Digest, Sealed: sealed}}})
	if _, err := ReadKeysPayload(ctx, f.store, chaining); !errors.Is(err, ErrInvalid) {
		t.Fatalf("an extension chaining a key: %v", err)
	}
}
