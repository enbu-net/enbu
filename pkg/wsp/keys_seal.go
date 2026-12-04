package wsp

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/hkdf"
	"crypto/sha512"
	"errors"
	"fmt"

	"github.com/enbu-net/enbu/pkg/secretmem"
	"github.com/opencontainers/go-digest"
)

// SealParent seals the key of parent with the key of its child bundle.
func SealParent(key, parentKey []byte, parent digest.Digest, nonce []byte) ([]byte, error) {
	return Seal(key, parentKey, chainAD(parent), nonce)
}

// OpenParent opens a key SealParent sealed.
func OpenParent(key []byte, c ChainedKey) ([]byte, error) {
	k, err := Open(key, c.Sealed, chainAD(c.Parent))
	if err != nil {
		return nil, err
	}
	if len(k) != KeySize {
		return nil, invalid("chained key has the wrong size")
	}
	return k, nil
}

func chainAD(parent digest.Digest) []byte {
	return []byte("enbu.keys-chain.v1\x00" + parent.String())
}

// StateAD binds a revision's ciphertext to the bundle whose key sealed it.
func StateAD(keys digest.Digest) []byte {
	return []byte("enbu.state-ciphertext.v1\x00" + keys.String())
}

// NonceSize is the size of the random nonce Seal needs.
const NonceSize = 24

// gcmNonceSize is the size of the AES-GCM nonce each one-time key comes with.
const gcmNonceSize = 12

// sealInfo separates the per-nonce keys from every other use of a resource key.
const sealInfo = "enbu.seal.v2"

// Seal encrypts plaintext with key under a random nonce the caller supplies,
// and returns the nonce followed by the ciphertext. HKDF-SHA384 of the key
// salted with the nonce gives a one-time AES-256 key and GCM nonce, so a
// random nonce is as safe as XChaCha20's and every primitive is in CNSA 2.0.
func Seal(key, plaintext, ad, nonce []byte) ([]byte, error) {
	if len(nonce) != NonceSize {
		return nil, fmt.Errorf("nonce must be %d bytes", NonceSize)
	}
	return secretmem.Run(func() ([]byte, error) {
		aead, iv, err := newAEAD(key, nonce)
		if err != nil {
			return nil, err
		}
		out := append([]byte(nil), nonce...)
		return aead.Seal(out, iv, plaintext, ad), nil
	})
}

// ErrSealed means a sealed value does not open with the key: it was sealed
// with another key, or changed.
var ErrSealed = errors.New("sealed value does not open with this key")

// Open decrypts what Seal returned.
func Open(key, sealed, ad []byte) ([]byte, error) {
	if len(sealed) < NonceSize {
		return nil, ErrSealed
	}
	return secretmem.Run(func() ([]byte, error) {
		aead, iv, err := newAEAD(key, sealed[:NonceSize])
		if err != nil {
			return nil, err
		}
		if len(sealed) < NonceSize+aead.Overhead() {
			return nil, ErrSealed
		}
		out, err := aead.Open(nil, iv, sealed[NonceSize:], ad)
		if err != nil {
			return nil, ErrSealed
		}
		return out, nil
	})
}

// newAEAD derives the one-time AES-256-GCM key and nonce of one sealed value.
func newAEAD(key, nonce []byte) (cipher.AEAD, []byte, error) {
	if len(key) != KeySize {
		return nil, nil, fmt.Errorf("key must be %d bytes", KeySize)
	}
	okm, err := hkdf.Key(sha512.New384, key, nonce, sealInfo, KeySize+gcmNonceSize)
	if err != nil {
		return nil, nil, err
	}
	block, err := aes.NewCipher(okm[:KeySize])
	if err != nil {
		return nil, nil, err
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, nil, err
	}
	return aead, okm[KeySize:], nil
}
