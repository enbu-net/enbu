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

func TestSealAuthorIndependentHeaderAndBounds(t *testing.T) {
	t.Parallel()
	ws, scope := nextwire.WorkspaceID{1}, nextwire.ScopeID{2}
	key := bytes.Repeat([]byte{7}, 32)
	plain := []byte("public synthetic payload")
	for _, n := range []int{0, 16, 31, 33} {
		if v, err := nextcandidate.SealSymmetric(make([]byte, n), plain, nil); v != nil || !errors.Is(err, artifact.ErrInvalid) {
			t.Fatal("wrong key size", n, err)
		}
	}
	if v, _, err := nextcandidate.SealPack(ws, scope, nextwire.Snapshot, key, plain, len(plain)-1, 4096); v != nil || !errors.Is(err, nextwire.ErrPayloadBudget) {
		t.Fatal("plain size", err)
	}
	if v, _, err := nextcandidate.SealPack(ws, scope, nextwire.Snapshot, key, plain, len(plain), 1); v != nil || err == nil {
		t.Fatal("wire size", err)
	}
	wire, id, err := nextcandidate.SealPack(ws, scope, nextwire.Snapshot, key, plain, len(plain), 4096)
	if err != nil {
		t.Fatal(err)
	}
	p, got, err := nextwire.DecodePack(wire, 4096)
	if err != nil || got != id || len(p.Payload) != 12+len(plain)+16 {
		t.Fatal(err)
	}
	// Hand-encoded canonical array; do not use the author AAD helper.
	aad := append([]byte{0x85, 0x69}, "enbu.pack"...)
	aad = append(append(aad, 0x01, 0x50), ws[:]...)
	aad = append(append(aad, 0x50), scope[:]...)
	aad = append(append(aad, 0x68), "snapshot"...)
	block, err := aes.NewCipher(key)
	if err != nil {
		t.Fatal(err)
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := gcm.Open(nil, p.Payload[:12], p.Payload[12:], aad)
	if err != nil || !bytes.Equal(raw, plain) {
		t.Fatal(err)
	}
	aad[len(aad)-1] ^= 1
	if raw, err := gcm.Open(nil, p.Payload[:12], p.Payload[12:], aad); raw != nil || err == nil {
		t.Fatal("wrong independent AAD accepted")
	}
}
