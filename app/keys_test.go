package app

import (
	"bytes"
	"context"
	"errors"
	"maps"
	"slices"
	"testing"

	agecrypto "filippo.io/age"
	"github.com/enbu-net/enbu/pkg/age"
	"github.com/enbu-net/enbu/pkg/apperr"
	"github.com/enbu-net/enbu/pkg/signing"
	"github.com/enbu-net/enbu/pkg/storage"
	"github.com/enbu-net/enbu/pkg/wsp"
	"github.com/opencontainers/go-digest"
)

// bundlesOf lists the verified key bundles storage holds for env.
func bundlesOf(t *testing.T, a *App, env string) map[digest.Digest]*wsp.VerifiedKeys {
	t.Helper()
	s, err := a.openSession(bg)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	all, err := wsp.LoadKeys(bg, s.store, s.view, s.workspace, s.resource(env))
	if err != nil {
		t.Fatal(err)
	}
	return all
}

// headState returns the only head of env.
func headState(t *testing.T, a *App, env string) *wsp.VerifiedState {
	t.Helper()
	s, err := a.openSession(bg)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	sv, err := s.loadResource(bg, s.resource(env))
	if err != nil {
		t.Fatal(err)
	}
	if len(sv.Heads) != 1 {
		t.Fatalf("%s has %d heads", env, len(sv.Heads))
	}
	return sv.Heads[0]
}

// keysFor returns every key of env's bundles that the identity of device
// holder opens, directly or through a chain, with no help from the app.
func keysFor(t *testing.T, observer, holder *App, env string) map[digest.Digest][]byte {
	t.Helper()
	ws := mustWorkspace(t, holder)
	d, err := holder.Identities.Load(ws)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = d.Identity.Close(); _ = d.Signer.Close() }()
	all := bundlesOf(t, observer, env)
	keys := map[digest.Digest][]byte{}
	payloads := map[digest.Digest]*wsp.KeysPayload{}
	for _, rev := range slices.Sorted(maps.Keys(all)) {
		p, err := wsp.ReadKeysPayload(bg, observer.Storage, all[rev])
		if err != nil {
			t.Fatal(err)
		}
		payloads[rev] = p
		if key, err := age.Decrypt(p.Wrapped, d.Identity); err == nil {
			keys[rev] = key
		}
	}
	for changed := true; changed; {
		changed = false
		for rev, p := range payloads {
			// An extension has the key of the bundle it extends.
			if base := all[rev].Extends; base != "" {
				switch {
				case keys[rev] == nil && keys[base] != nil && all[rev].Opens(keys[base]):
					keys[rev], changed = keys[base], true
				case keys[rev] != nil && keys[base] == nil:
					keys[base], changed = keys[rev], true
				}
			}
			if keys[rev] == nil {
				continue
			}
			for _, c := range p.Chain {
				if keys[c.Parent] != nil {
					continue
				}
				k, err := wsp.OpenParent(keys[rev], c)
				if err != nil {
					t.Fatal(err)
				}
				keys[c.Parent], changed = k, true
			}
		}
	}
	return keys
}

func TestWritesReuseTheKeyWhileTheReadersStay(t *testing.T) {
	t.Parallel()
	alice := newAlice(t)
	before := len(bundlesOf(t, alice, "default"))
	for _, v := range []string{"v2", "v3"} {
		if err := alice.EditSecret(bg, "default", "KEY", v); err != nil {
			t.Fatal(err)
		}
	}
	if got := len(bundlesOf(t, alice, "default")); got != before || got != 1 {
		t.Fatalf("bundles = %d, want the founder's one", got)
	}
}

// Approving a member wraps the key for the new member alone, in a bundle that
// extends the old one, so the new member reads the revisions from before its
// approval and storage grows by one wrap, not one per reader.
func TestApprovalChainsTheHistoryForTheNewMember(t *testing.T) {
	t.Parallel()
	alice := newAlice(t)
	old := headState(t, alice, "default")
	bob := approved(t, alice)
	all := bundlesOf(t, alice, "default")
	heads := wsp.KeyHeads(all)
	if len(all) != 2 || len(heads) != 1 || heads[0].Extends != old.Keys || !slices.Equal(heads[0].Readers, []signing.DeviceID{signing.DeviceID(selfID(t, bob))}) {
		t.Fatalf("approval did not chain the old key: %d bundles, heads %+v", len(all), heads)
	}
	keys := keysFor(t, alice, bob, "default")
	if keys[old.Keys] == nil {
		t.Fatal("the new member cannot reach the key of the history")
	}
	s, err := bob.openSession(bg)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	got, err := s.decrypt(bg, old)
	if err != nil || explode(got)["KEY"] != "v1" {
		t.Fatalf("the new member reads the old revision: %v %v", got, err)
	}
}

// After a removal the next revision is sealed with a key the removed device
// cannot reach, while what it already could read stays readable to it: no
// key reaches back into the future.
func TestRemovedMemberCannotReachTheNewKey(t *testing.T) {
	t.Parallel()
	alice := newAlice(t)
	bob := approved(t, alice)
	seen := headState(t, alice, "default")
	if err := alice.RemoveMember(bg, string(selfID(t, bob))); err != nil {
		t.Fatal(err)
	}
	if err := alice.EditSecret(bg, "default", "KEY", "after-removal"); err != nil {
		t.Fatal(err)
	}
	now := headState(t, alice, "default")
	if now.Keys == seen.Keys {
		t.Fatal("the removal kept the old key")
	}
	keys := keysFor(t, alice, bob, "default")
	if keys[now.Keys] != nil {
		t.Fatal("the removed member reaches the new key")
	}
	if keys[seen.Keys] == nil {
		t.Fatal("the fixture lost the removed member's old key")
	}
	if k := keysFor(t, alice, alice, "default"); k[now.Keys] == nil || k[seen.Keys] == nil {
		t.Fatal("the remaining member lost a key")
	}
}

func selfID(t *testing.T, a *App) string {
	t.Helper()
	ws := mustWorkspace(t, a)
	return string(a.selfDevice(ws))
}

// A head bundle that lists this device but does not wrap the key for it, or
// that a removed member signed, is never reused: the writer publishes a new
// bundle wrapped for the readers it verified.
func TestWriterReplacesABundleItCannotTrust(t *testing.T) {
	t.Parallel()
	for _, tc := range []string{"not wrapped for the writer", "signed by a removed member"} {
		t.Run(tc, func(t *testing.T) {
			t.Parallel()

			alice := newAlice(t)
			bob := approved(t, alice)
			s, err := alice.openSession(bg)
			if err != nil {
				t.Fatal(err)
			}
			resource := s.resource("default")
			control := s.head.Digest
			s.Close()
			author := alice
			if tc == "signed by a removed member" {
				author = bob
			}
			// A bundle whose readers claim both members, wrapped for an outsider.
			planted := sealFor(t, alice.Storage, author, mustWorkspace(t, alice), resource, control, []byte("{}"), mustKeyPair(t).PublicKey)
			plantedReaders(t, alice, planted.keys, resource)
			if tc == "signed by a removed member" {
				if err := alice.RemoveMember(bg, selfID(t, bob)); err != nil {
					t.Fatal(err)
				}
			}
			if err := alice.EditSecret(bg, "default", "KEY", "v2"); err != nil {
				t.Fatal(err)
			}
			head := headState(t, alice, "default")
			if head.Keys == planted.keys {
				t.Fatal("the writer reused a bundle it cannot trust")
			}
			if got := listOK(t, alice); got["KEY"] != "v2" {
				t.Fatalf("secrets = %v", got)
			}
		})
	}
}

// plantedReaders checks the planted bundle is a head that claims a reader set
// a writer could mistake for the real one.
func plantedReaders(t *testing.T, a *App, rev digest.Digest, resource string) {
	t.Helper()
	all := bundlesOf(t, a, "default")
	k, ok := all[rev]
	if !ok || k.Resource != resource {
		t.Fatalf("planted bundle not listed: %v", ok)
	}
}

// Two devices that change the key at once publish two bundles; the next
// change chains both, so whoever reads after it reaches both branches.
func TestConcurrentRotationsAreJoinedByTheNext(t *testing.T) {
	t.Parallel()
	alice := newAlice(t)
	bob := approved(t, alice)
	// Both sessions read the bundles before either publishes.
	var sessions []*session
	for _, a := range []*App{alice, bob} {
		s, err := a.openSession(bg)
		if err != nil {
			t.Fatal(err)
		}
		defer s.Close()
		if err := s.loadBundles(bg, s.resource("default")); err != nil {
			t.Fatal(err)
		}
		sessions = append(sessions, s)
	}
	var heads []digest.Digest
	for _, s := range sessions {
		resource := s.resource("default")
		readers, err := s.readers(resource)
		if err != nil {
			t.Fatal(err)
		}
		k, _, err := s.rotateKeys(bg, resource, readers)
		if err != nil {
			t.Fatal(err)
		}
		heads = append(heads, k.Digest)
	}
	if got := wsp.KeyHeads(bundlesOf(t, alice, "default")); len(got) != 2 {
		t.Fatalf("heads = %d, want the two rotations", len(got))
	}
	carol := approved(t, alice)
	joined := wsp.KeyHeads(bundlesOf(t, alice, "default"))
	if len(joined) != 1 || !slices.Contains(joined[0].Parents, heads[0]) || !slices.Contains(joined[0].Parents, heads[1]) {
		t.Fatalf("the next rotation did not join both heads: %+v", joined)
	}
	keys := keysFor(t, alice, carol, "default")
	if keys[heads[0]] == nil || keys[heads[1]] == nil {
		t.Fatal("the new member cannot reach both branches")
	}
}

// A revision whose key no bundle this device can open leads to reads as
// "not shared with this device", the same error decrypting for someone else gave.
func TestUnreachableKeyReadsAsNotForThisDevice(t *testing.T) {
	t.Parallel()
	alice := newAlice(t)
	s, err := alice.openSession(bg)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	resource := s.resource("default")
	payload := sealFor(t, alice.Storage, alice, s.workspace, resource, s.head.Digest, []byte(`{"K":"v"}`), mustKeyPair(t).PublicKey)
	rev := publishRevision(t, alice.Storage, alice, s.workspace, resource, s.head.Digest, payload, headState(t, alice, "default").Digest)
	sv, err := s.loadResource(bg, resource)
	if err != nil {
		t.Fatal(err)
	}
	_, err = s.decrypt(bg, sv.States[rev])
	var noMatch *agecrypto.NoIdentityMatchError
	if !errors.As(err, &noMatch) {
		t.Fatalf("unreachable key: %v", err)
	}
	// A bundle storage lost is a rollback, not a key this device lacks.
	gone := sv.States[rev]
	gone.Keys = digest.FromString("lost bundle")
	s.keys = nil
	if _, err := s.open(bg, gone, []byte("x")); !apperr.Is(err, apperr.CodeRollback) {
		t.Fatalf("missing bundle: %v", err)
	}
}

// A removed member can still sign a bundle under the Control it knew and name
// any bundle as its parent. A chain entry that yields a key other than the
// one the parent committed to is ignored, so it cannot stop a newer member
// from reading the history.
func TestForgedChainEntryCannotReplaceAParentKey(t *testing.T) {
	t.Parallel()
	alice := newAlice(t)
	bob := approved(t, alice)
	old := headState(t, alice, "default")
	bobs, err := bob.openSession(bg)
	if err != nil {
		t.Fatal(err)
	}
	knew := bobs.head.Digest
	bobs.Close()
	if err := alice.RemoveMember(bg, selfID(t, bob)); err != nil {
		t.Fatal(err)
	}
	carol := approved(t, alice)
	ws := mustWorkspace(t, alice)
	members, err := alice.ListMembers(bg)
	if err != nil {
		t.Fatal(err)
	}
	var carolsRecipient string
	for _, m := range members {
		if m.DeviceID == selfID(t, carol) {
			carolsRecipient = m.Recipient
		}
	}
	// Bob's bundle: a key wrapped for carol that "chains" a fake key for
	// the bundle of the oldest revision.
	signer, err := loadSigner(bob, ws)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = signer.Close() }()
	key, fake := make([]byte, wsp.KeySize), make([]byte, wsp.KeySize)
	key[0], fake[0] = 1, 2
	nonce := make([]byte, wsp.NonceSize)
	sealed, err := wsp.SealParent(key, fake, old.Keys, nonce)
	if err != nil {
		t.Fatal(err)
	}
	wrapped, err := age.EncryptForPublicKeys(key, []string{carolsRecipient})
	if err != nil {
		t.Fatal(err)
	}
	payload, err := wsp.EncodeKeysPayload(wsp.KeysPayload{Wrapped: wrapped, Chain: []wsp.ChainedKey{{Parent: old.Keys, Sealed: sealed}}})
	if err != nil {
		t.Fatal(err)
	}
	resource := old.Resource
	readers := []signing.DeviceID{signer.Public().DeviceID(), signing.DeviceID(selfID(t, carol))}
	slices.Sort(readers)
	k := wsp.Keys{Workspace: ws, Resource: resource, Parents: []digest.Digest{old.Keys}, Control: knew,
		Readers: readers, Payload: digest.FromBytes(payload), KeyCommit: wsp.KeyCommitment(key), Author: signer.Public().DeviceID()}
	blob, err := wsp.SignKeys(k, signer)
	if err != nil {
		t.Fatal(err)
	}
	if err := alice.Storage.Publish(bg, storage.Object{Kind: storage.KindKeys, Scope: k.Scope(), Rev: digest.FromBytes(blob), Head: blob, Payload: payload}); err != nil {
		t.Fatal(err)
	}
	s, err := carol.openSession(bg)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	// With the forged bundle the only route, the old key stays closed
	// instead of becoming the fake one.
	forged := digest.FromBytes(blob)
	if err := s.loadBundles(bg, resource); err != nil {
		t.Fatal(err)
	}
	for d := range s.ring().bundles {
		if d != forged && d != old.Keys {
			delete(s.ring().bundles, d)
		}
	}
	if key, err := s.openKey(bg, resource, old.Keys, map[digest.Digest]bool{}); err != nil || key != nil {
		t.Fatalf("the forged chain entry opened a key: %x %v", key, err)
	}
	if s.ring().keys[forged] == nil {
		t.Fatal("the fixture's forged bundle did not open for carol")
	}
	// With every route, the history reads.
	s.keys = nil
	got, err := s.decrypt(bg, old)
	if err != nil || explode(got)["KEY"] != "v1" {
		t.Fatalf("history after a forged chain entry: %v %v", got, err)
	}
}

// A removed member can still sign bundles that verify (its old ones must, for
// history), so it can plant ones nobody can use: a wrap that does not parse,
// or a payload that does not chain the parents it names. Neither stops a
// write, the history read, or a newcomer reading the history.
func TestPlantedUnusableBundlesStopNobody(t *testing.T) {
	t.Parallel()
	alice := newAlice(t)
	bob := approved(t, alice)
	bobs, err := bob.openSession(bg)
	if err != nil {
		t.Fatal(err)
	}
	knew := bobs.head.Digest
	bobs.Close()
	if err := alice.RemoveMember(bg, selfID(t, bob)); err != nil {
		t.Fatal(err)
	}
	if err := alice.EditSecret(bg, "default", "KEY", "after-removal"); err != nil {
		t.Fatal(err)
	}
	head := headState(t, alice, "default")
	ws := mustWorkspace(t, alice)
	signer, err := loadSigner(bob, ws)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = signer.Close() }()
	readers := []signing.DeviceID{signer.Public().DeviceID(), signing.DeviceID(selfID(t, alice))}
	slices.Sort(readers)
	plant := func(key []byte, payload wsp.KeysPayload) {
		t.Helper()
		data, err := wsp.EncodeKeysPayload(payload)
		if err != nil {
			t.Fatal(err)
		}
		k := wsp.Keys{Workspace: ws, Resource: head.Resource, Parents: []digest.Digest{head.Keys}, Control: knew,
			Readers: readers, Payload: digest.FromBytes(data), KeyCommit: wsp.KeyCommitment(key), Author: signer.Public().DeviceID()}
		blob, err := wsp.SignKeys(k, signer)
		if err != nil {
			t.Fatal(err)
		}
		if err := alice.Storage.Publish(bg, storage.Object{Kind: storage.KindKeys, Scope: k.Scope(), Rev: digest.FromBytes(blob), Head: blob, Payload: data}); err != nil {
			t.Fatal(err)
		}
	}
	zero := make([]byte, wsp.KeySize)
	sealed := make([]byte, 64)
	plant(zero, wsp.KeysPayload{Wrapped: []byte("not an age file"), Chain: []wsp.ChainedKey{{Parent: head.Keys, Sealed: sealed}}})
	plant(zero, wsp.KeysPayload{Wrapped: []byte("chains nothing")})
	// A key alice opens, whose chain entry for the head carries another key:
	// it must not take the head's place when alice rotates.
	members, err := alice.ListMembers(bg)
	if err != nil {
		t.Fatal(err)
	}
	var alicesRecipient string
	for _, m := range members {
		if m.DeviceID == selfID(t, alice) {
			alicesRecipient = m.Recipient
		}
	}
	opened := bytes.Repeat([]byte{3}, wsp.KeySize)
	wrapped, err := age.EncryptForPublicKeys(opened, []string{alicesRecipient})
	if err != nil {
		t.Fatal(err)
	}
	wrong, err := wsp.SealParent(opened, bytes.Repeat([]byte{4}, wsp.KeySize), head.Keys, make([]byte, wsp.NonceSize))
	if err != nil {
		t.Fatal(err)
	}
	plant(opened, wsp.KeysPayload{Wrapped: wrapped, Chain: []wsp.ChainedKey{{Parent: head.Keys, Sealed: wrong}}})

	if err := alice.EditSecret(bg, "default", "KEY", "after-planting"); err != nil {
		t.Fatalf("write with planted bundles: %v", err)
	}
	if history, err := alice.ListHistory(bg, "default"); err != nil || len(history) == 0 {
		t.Fatalf("history with planted bundles: %v %v", history, err)
	}
	carol := approved(t, alice)
	history, err := carol.ListHistory(bg, "default")
	if err != nil {
		t.Fatal(err)
	}
	want, err := alice.ListHistory(bg, "default")
	if err != nil {
		t.Fatal(err)
	}
	if len(history) != len(want) {
		t.Fatalf("the newcomer reads %d revisions of the history, want %d", len(history), len(want))
	}
}

// An extension adds its readers to the key only when a device that reads the
// key signed it: any member can sign one, and an extension from a device that
// does not know the key wraps nothing usable, so writers must not count its
// readers as served.
func TestExtensionFromANonReaderAddsNobody(t *testing.T) {
	t.Parallel()
	const resource = "secrets/x"
	alice, bob, carol := signing.DeviceID("alice"), signing.DeviceID("bob"), signing.DeviceID("carol")
	base := &wsp.VerifiedKeys{Digest: digest.FromString("base"), Keys: wsp.Keys{Resource: resource, Readers: []signing.DeviceID{alice}, Author: alice}}
	byReader := &wsp.VerifiedKeys{Digest: digest.FromString("by reader"), Keys: wsp.Keys{Resource: resource, Readers: []signing.DeviceID{bob},
		Author: alice, Extends: base.Digest, Parents: []digest.Digest{base.Digest}}}
	byStranger := &wsp.VerifiedKeys{Digest: digest.FromString("by stranger"), Keys: wsp.Keys{Resource: resource, Readers: []signing.DeviceID{carol},
		Author: carol, Extends: byReader.Digest, Parents: []digest.Digest{byReader.Digest}}}
	orphan := &wsp.VerifiedKeys{Digest: digest.FromString("orphan"), Keys: wsp.Keys{Resource: resource, Readers: []signing.DeviceID{carol},
		Author: alice, Extends: digest.FromString("missing"), Parents: []digest.Digest{digest.FromString("missing")}}}
	s := &session{}
	for _, k := range []*wsp.VerifiedKeys{base, byReader, byStranger, orphan} {
		s.ring().bundles[k.Digest] = k
	}
	for _, tc := range []struct {
		k    *wsp.VerifiedKeys
		want []signing.DeviceID
	}{
		{base, []signing.DeviceID{alice}},
		{byReader, []signing.DeviceID{alice, bob}},
		{byStranger, []signing.DeviceID{alice, bob}},
		{orphan, nil},
	} {
		if got := s.effectiveReaders(tc.k); !slices.Equal(got, tc.want) {
			t.Errorf("%s: readers %v, want %v", tc.k.Digest, got, tc.want)
		}
	}
}

// Reading through a long chain of extensions reads the bundles through the
// head cache: a device that already holds their heads asks storage again
// only for the one the revision names.
func TestExtensionChainsReadThroughTheHeadCache(t *testing.T) {
	t.Parallel()
	alice := newAlice(t)
	// The first member's key is wrapped at the far end of the chain.
	first := approved(t, alice)
	for range 4 {
		approved(t, alice)
	}
	if err := alice.EditSecret(bg, "default", "KEY", "v2"); err != nil {
		t.Fatal(err)
	}
	if _, err := first.ListSecrets(bg, "default"); err != nil {
		t.Fatal(err)
	}
	counted := &countingStore{Store: first.Storage}
	first.Storage = counted
	if _, err := first.ListSecrets(bg, "default"); err != nil {
		t.Fatal(err)
	}
	if n := counted.heads[storage.KindKeys]; n > 1 {
		t.Fatalf("a second read fetched %d key bundle heads again", n)
	}
}

type countingStore struct {
	storage.Store
	heads map[storage.Kind]int
}

func (c *countingStore) FetchHead(ctx context.Context, kind storage.Kind, scope string, rev digest.Digest) ([]byte, error) {
	if c.heads == nil {
		c.heads = map[storage.Kind]int{}
	}
	c.heads[kind]++
	return c.Store.FetchHead(ctx, kind, scope, rev)
}

// Readers worked out before an extension's base was loaded are not kept: once
// the base is in the ring, the extension counts its readers too.
func TestExtensionReadersAreWorkedOutAgainOnceItsBaseIsLoaded(t *testing.T) {
	t.Parallel()
	const resource = "secrets/x"
	alice, bob := signing.DeviceID("alice"), signing.DeviceID("bob")
	base := &wsp.VerifiedKeys{Digest: digest.FromString("base"), Keys: wsp.Keys{Resource: resource, Readers: []signing.DeviceID{alice}, Author: alice}}
	ext := &wsp.VerifiedKeys{Digest: digest.FromString("ext"), Keys: wsp.Keys{Resource: resource, Readers: []signing.DeviceID{bob},
		Author: alice, Extends: base.Digest, Parents: []digest.Digest{base.Digest}}}
	s := &session{}
	s.ring().bundles[ext.Digest] = ext
	if got := s.effectiveReaders(ext); got != nil {
		t.Fatalf("readers without the base: %v", got)
	}
	s.ring().bundles[base.Digest] = base
	if got := s.effectiveReaders(ext); !slices.Equal(got, []signing.DeviceID{alice, bob}) {
		t.Fatalf("readers once the base is loaded: %v", got)
	}
}
