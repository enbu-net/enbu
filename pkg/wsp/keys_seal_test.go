package wsp

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/hkdf"
	"crypto/sha512"
	"errors"
	"testing"
)

// TestSealIsAES256GCMUnderAPerNonceKey pins the construction: HKDF-SHA384 of
// the bundle key salted with the nonce gives a one-time AES-256-GCM key and nonce.
func TestSealIsAES256GCMUnderAPerNonceKey(t *testing.T) {
	t.Parallel()
	key := bytes.Repeat([]byte{7}, KeySize)
	nonce := bytes.Repeat([]byte{9}, NonceSize)
	ad := StateAD("sha256:a")
	sealed, err := Seal(key, []byte("secret"), ad, nonce)
	if err != nil {
		t.Fatal(err)
	}
	okm, err := hkdf.Key(sha512.New384, key, nonce, "enbu.seal.v2", 44)
	if err != nil {
		t.Fatal(err)
	}
	block, err := aes.NewCipher(okm[:32])
	if err != nil {
		t.Fatal(err)
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		t.Fatal(err)
	}
	want := append(append([]byte(nil), nonce...), gcm.Seal(nil, okm[32:], []byte("secret"), ad)...)
	if !bytes.Equal(sealed, want) {
		t.Fatalf("Seal = %x, want %x", sealed, want)
	}
}

func TestOpenRefusesAChangedNonce(t *testing.T) {
	t.Parallel()
	key := bytes.Repeat([]byte{7}, KeySize)
	sealed, err := Seal(key, []byte("secret"), nil, bytes.Repeat([]byte{9}, NonceSize))
	if err != nil {
		t.Fatal(err)
	}
	sealed[0] ^= 1
	if _, err := Open(key, sealed, nil); !errors.Is(err, ErrSealed) {
		t.Fatalf("Open(changed nonce) = %v, want ErrSealed", err)
	}
	if _, err := Open(key, sealed[:NonceSize-1], nil); !errors.Is(err, ErrSealed) {
		t.Fatalf("Open(short) = %v, want ErrSealed", err)
	}
}

func TestKeyCommitmentIsSHA384(t *testing.T) {
	t.Parallel()
	if got := len(KeyCommitment(bytes.Repeat([]byte{1}, KeySize))); got != sha512.Size384 {
		t.Fatalf("len(KeyCommitment) = %d, want %d", got, sha512.Size384)
	}
}
