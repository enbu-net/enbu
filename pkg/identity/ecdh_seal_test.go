package identity

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/ecdh"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"crypto/sha512"
	"hash"
	"testing"
)

func TestECDHSealRoundTrip(t *testing.T) {
	t.Parallel()
	k, err := ecdh.P256().GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	secret := bytes.Repeat([]byte{7}, 64)
	sealed, err := sealToECDH(k.PublicKey(), secret)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(sealed, secret) {
		t.Fatal("sealed data contains the secret")
	}
	key := &softwareHardwareKey{PrivateKey: k}
	out, err := openFromECDH(key, sealed)
	if err != nil || !bytes.Equal(out, secret) {
		t.Fatalf("open: %x %v", out, err)
	}
	if key.calls != 1 {
		t.Fatalf("open ran %d key exchanges, want 1", key.calls)
	}
	again, err := sealToECDH(k.PublicKey(), secret)
	if err != nil || bytes.Equal(again, sealed) {
		t.Fatal("two seals of the same secret are identical")
	}
}

func TestECDHSealRefusesOtherKeyAndTampering(t *testing.T) {
	t.Parallel()
	k, _ := ecdh.P256().GenerateKey(rand.Reader)
	other, _ := ecdh.P256().GenerateKey(rand.Reader)
	sealed, err := sealToECDH(k.PublicKey(), []byte("seed"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := openFromECDH(&softwareHardwareKey{PrivateKey: other}, sealed); err == nil {
		t.Fatal("another key opened the seal")
	}
	for i := range sealed {
		bad := append([]byte(nil), sealed...)
		bad[i] ^= 1
		if _, err := openFromECDH(&softwareHardwareKey{PrivateKey: k}, bad); err == nil {
			t.Fatalf("opened a seal changed at byte %d", i)
		}
	}
	if _, err := openFromECDH(&softwareHardwareKey{PrivateKey: k}, sealed[:65]); err == nil {
		t.Fatal("opened a seal without ciphertext")
	}
	if _, err := sealToECDH(nil, []byte("seed")); err == nil {
		t.Fatal("sealed to a nil key")
	}
	x, _ := ecdh.X25519().GenerateKey(rand.Reader)
	if _, err := sealToECDH(x.PublicKey(), []byte("seed")); err == nil {
		t.Fatal("sealed to an X25519 key")
	}
}

// sealWith seals secret to pub as sealToECDH does, but with the KDF hash and
// label given, so a test can build what an independent implementation, or the
// format before HKDF-SHA384, would write.
func sealWith(t *testing.T, pub *ecdh.PublicKey, h func() hash.Hash, info string, secret []byte) []byte {
	t.Helper()
	eph, err := ecdh.P256().GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	shared, err := eph.ECDH(pub)
	if err != nil {
		t.Fatal(err)
	}
	share := eph.PublicKey().Bytes()
	key, err := hkdf.Key(h, shared, append(append([]byte(nil), share...), pub.Bytes()...), info, 32)
	if err != nil {
		t.Fatal(err)
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		t.Fatal(err)
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		t.Fatal(err)
	}
	return gcm.Seal(share, make([]byte, gcm.NonceSize()), secret, nil)
}

// TestECDHSealIsHKDFSHA384 pins the construction against an independent
// computation, and refuses a seed sealed with the HKDF-SHA256 format before it.
func TestECDHSealIsHKDFSHA384(t *testing.T) {
	t.Parallel()
	k, err := ecdh.P256().GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	key := &softwareHardwareKey{PrivateKey: k}
	secret := bytes.Repeat([]byte{9}, 64)
	sealed := sealWith(t, k.PublicKey(), sha512.New384, "enbu identity ML-KEM seed seal v2", secret)
	if out, err := openFromECDH(key, sealed); err != nil || !bytes.Equal(out, secret) {
		t.Fatalf("open(independent HKDF-SHA384 seal) = %x, %v", out, err)
	}
	old := sealWith(t, k.PublicKey(), sha256.New, "enbu identity ML-KEM seed seal v1", secret)
	if _, err := openFromECDH(key, old); err == nil {
		t.Fatal("a seed sealed with HKDF-SHA256 opened")
	}
}
