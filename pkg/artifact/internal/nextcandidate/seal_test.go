package nextcandidate_test

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"errors"
	"testing"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/internal/nextcandidate"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
)

// openGCM opens nonce || ciphertext || tag without the code under test.
func openGCM(t *testing.T, key, wire, aad []byte) ([]byte, error) {
	t.Helper()
	block, err := aes.NewCipher(key)
	if err != nil {
		t.Fatal(err)
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		t.Fatal(err)
	}
	return aead.Open(nil, wire[:12], wire[12:], aad)
}

func TestSealPackFollowsPackAEAD(t *testing.T) {
	t.Parallel()
	workspace, scope := nextwire.WorkspaceID{1}, nextwire.ScopeID{2}
	key, plain := bytes.Repeat([]byte{7}, 32), []byte("public synthetic payload")
	wire, id, err := nextcandidate.SealPack(workspace, scope, nextwire.Snapshot, key, plain, 1024, 4096)
	if err != nil {
		t.Fatal(err)
	}
	pack, got, err := nextwire.DecodePack(wire, 4096)
	if err != nil || got != id || len(pack.Payload) != 12+len(plain)+16 {
		t.Fatal(got, len(pack.Payload), err)
	}
	// ["enbu.pack", 1, workspace, scope, content] encoded by hand.
	aad := func(content string) []byte {
		out := append([]byte{0x85, 0x69}, "enbu.pack"...)
		out = append(append(out, 0x01, 0x50), workspace[:]...)
		out = append(append(out, 0x50), scope[:]...)
		return append(append(out, 0x60|byte(len(content))), content...)
	}
	if out, err := openGCM(t, key, pack.Payload, aad("snapshot")); err != nil || !bytes.Equal(out, plain) {
		t.Fatal(out, err)
	}
	if _, err := openGCM(t, key, pack.Payload, aad("coverage")); err == nil {
		t.Fatal("payload opened as another content kind")
	}
	again, other, err := nextcandidate.SealPack(workspace, scope, nextwire.Snapshot, key, plain, 1024, 4096)
	if err != nil || other == id || bytes.Equal(again, wire) {
		t.Fatal("nonce repeated", err)
	}
}

func TestSealRejectsKeyAndSizeErrors(t *testing.T) {
	t.Parallel()
	for _, n := range []int{0, 16, 31, 33} {
		if _, err := nextcandidate.Seal(make([]byte, n), nil, nil); !errors.Is(err, artifact.ErrInvalid) {
			t.Fatal(n, err)
		}
	}
	if _, _, err := nextcandidate.SealPack(nextwire.WorkspaceID{}, nextwire.ScopeID{}, nextwire.Snapshot, make([]byte, 32), make([]byte, 2), 1, 4096); !errors.Is(err, nextwire.ErrPayloadBudget) {
		t.Fatal(err)
	}
}
