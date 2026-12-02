package app

import (
	"bytes"
	"fmt"
	"reflect"
	"testing"

	"github.com/enbu-net/enbu/pkg/age"
	"github.com/enbu-net/enbu/pkg/signing"
	"github.com/enbu-net/enbu/pkg/storage"
	"github.com/enbu-net/enbu/pkg/wsp"
	"github.com/opencontainers/go-digest"
)

func TestHistoryPreservesAncestryAcrossUnreadableRevisions(t *testing.T) {
	t.Parallel()
	for _, backward := range []bool{false, true} {
		for _, gap := range []int{1, 2} {
			t.Run(fmt.Sprintf("backward-%t/gap-%d", backward, gap), func(t *testing.T) {
				t.Parallel()

				currentKey, historicalKey := mustKeyPair(t), mustKeyPair(t)
				a := newTestApp(t, "owner", "repo", "default", currentKey, nil)
				s, err := a.openSession(bg)
				if err != nil {
					t.Fatal(err)
				}
				defer s.Close()
				workspace := mustWorkspace(t, a)
				at := int64(1000)
				if backward {
					at = 4000
				}
				publish := func(recipient string, values map[string]string, parents ...digest.Digest) digest.Digest {
					cipher := sealFor(t, a.Storage, a, workspace, s.resource("default"), s.head.Digest, encodeSecrets(asEnvContent(values)), recipient)
					rev := publishRevisionAt(t, a.Storage, a, workspace, s.resource("default"), s.head.Digest, cipher, at, parents...)
					if backward {
						at -= 1000
					}
					return rev
				}
				oldValues := map[string]string{"OLD_ONLY": "old", "CHANGED": "old"}
				old := publish(currentKey.PublicKey, oldValues)
				parent := old
				for range gap {
					// This client has lost the key for these historical revisions.
					parent = publish(historicalKey.PublicKey, map[string]string{"HIDDEN": "not readable"}, parent)
				}
				latest := publish(currentKey.PublicKey, map[string]string{"NEW_ONLY": "new", "CHANGED": "new"}, parent)
				entries, err := a.ListHistory(bg, "default")
				if err != nil || len(entries) != 2 || entries[0].Tag != old.Encoded() || entries[1].Tag != latest.Encoded() {
					t.Fatalf("history lost ancestry through an unreadable key epoch: entries=%v error=%v", entries, err)
				}
				diff, err := a.DiffHistory(bg, "default", 1, 2)
				want := &Diff{Added: []string{"NEW_ONLY"}, Removed: []string{"OLD_ONLY"}, Modified: []string{"CHANGED"}}
				if err != nil || !reflect.DeepEqual(diff, want) {
					t.Fatalf("history indices reversed the diff: got=%+v want=%+v error=%v", diff, want, err)
				}
				if err := a.RestoreHistory(bg, "default", 1); err != nil {
					t.Fatal(err)
				}
				values, err := a.ListSecrets(bg, "default")
				if err != nil || !reflect.DeepEqual(values, oldValues) {
					t.Fatalf("restoring index 1 selected the wrong side of the key gap: %v %v", values, err)
				}
			})
		}
	}
}

// A revision this device could not read is not remembered as unreadable: once
// a later bundle chains its key to this device, the history shows it.
func TestHistoryShowsARevisionOnceItsKeyIsChained(t *testing.T) {
	t.Parallel()
	currentKey, historicalKey := mustKeyPair(t), mustKeyPair(t)
	a := newTestApp(t, "owner", "repo", "default", currentKey, nil)
	s, err := a.openSession(bg)
	if err != nil {
		t.Fatal(err)
	}
	workspace, resource, control := mustWorkspace(t, a), s.resource("default"), s.head.Digest
	s.Close()
	first := publishRevision(t, a.Storage, a, workspace, resource, control,
		sealFor(t, a.Storage, a, workspace, resource, control, encodeSecrets(asEnvContent(map[string]string{"A": "1"})), currentKey.PublicKey))
	hidden := sealFor(t, a.Storage, a, workspace, resource, control, encodeSecrets(asEnvContent(map[string]string{"A": "2"})), historicalKey.PublicKey)
	publishRevision(t, a.Storage, a, workspace, resource, control, hidden, first)
	if entries, err := a.ListHistory(bg, "default"); err != nil || len(entries) != 1 {
		t.Fatalf("before the chain: %v %v", entries, err)
	}
	chainTo(t, a, workspace, resource, control, hidden, currentKey.PublicKey)
	if entries, err := a.ListHistory(bg, "default"); err != nil || len(entries) != 2 {
		t.Fatalf("after the chain: %v %v", entries, err)
	}
}

// chainTo publishes a bundle, wrapped for recipient, whose chain carries the
// key of hidden: someone who reads it passes its key on.
func chainTo(t *testing.T, a *App, workspace, resource string, control digest.Digest, hidden sealed, recipient string) {
	t.Helper()
	signer, err := loadSigner(a, workspace)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = signer.Close() }()
	key := bytes.Repeat([]byte{9}, wsp.KeySize)
	chained, err := wsp.SealParent(key, hidden.key, hidden.keys, bytes.Repeat([]byte{1}, wsp.NonceSize))
	if err != nil {
		t.Fatal(err)
	}
	wrapped, err := age.EncryptForPublicKeys(key, []string{recipient})
	if err != nil {
		t.Fatal(err)
	}
	payload, err := wsp.EncodeKeysPayload(wsp.KeysPayload{Wrapped: [][]byte{wrapped}, Chain: []wsp.ChainedKey{{Parent: hidden.keys, Sealed: chained}}})
	if err != nil {
		t.Fatal(err)
	}
	k := wsp.Keys{Workspace: workspace, Resource: resource, Parents: []digest.Digest{hidden.keys}, Control: control,
		Readers: []signing.DeviceID{signer.Public().DeviceID()}, Payload: digest.FromBytes(payload), KeyCommit: wsp.KeyCommitment(key), Author: signer.Public().DeviceID()}
	blob, err := wsp.SignKeys(k, signer)
	if err != nil {
		t.Fatal(err)
	}
	if err := a.Storage.Publish(bg, storage.Object{Kind: storage.KindKeys, Scope: k.Scope(), Rev: digest.FromBytes(blob), Head: blob, Payload: payload}); err != nil {
		t.Fatal(err)
	}
}

// A revision that repeats a parent this device could not read is listed until
// the parent's key reaches it, then left out like any re-encryption.
func TestHistoryRechecksARepeatOnceItsParentIsReadable(t *testing.T) {
	t.Parallel()
	currentKey, historicalKey := mustKeyPair(t), mustKeyPair(t)
	a := newTestApp(t, "owner", "repo", "default", currentKey, nil)
	s, err := a.openSession(bg)
	if err != nil {
		t.Fatal(err)
	}
	workspace, resource, control := mustWorkspace(t, a), s.resource("default"), s.head.Digest
	s.Close()
	seal := func(values map[string]string, recipient string) sealed {
		return sealFor(t, a.Storage, a, workspace, resource, control, encodeSecrets(asEnvContent(values)), recipient)
	}
	first := publishRevision(t, a.Storage, a, workspace, resource, control, seal(map[string]string{"A": "1"}, currentKey.PublicKey))
	hidden := seal(map[string]string{"A": "2"}, historicalKey.PublicKey)
	parent := publishRevision(t, a.Storage, a, workspace, resource, control, hidden, first)
	repeat := publishRevision(t, a.Storage, a, workspace, resource, control, seal(map[string]string{"A": "2"}, currentKey.PublicKey), parent)
	tags := func() []string {
		entries, err := a.ListHistory(bg, "default")
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, e := range entries {
			out = append(out, e.Tag)
		}
		return out
	}
	if got := tags(); !reflect.DeepEqual(got, []string{first.Encoded(), repeat.Encoded()}) {
		t.Fatalf("before the chain: %v", got)
	}
	chainTo(t, a, workspace, resource, control, hidden, currentKey.PublicKey)
	if got := tags(); !reflect.DeepEqual(got, []string{first.Encoded(), parent.Encoded()}) {
		t.Fatalf("after the chain the repeat is still listed: %v", got)
	}
}
