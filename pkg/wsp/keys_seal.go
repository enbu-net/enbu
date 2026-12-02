package wsp

import (
	"crypto/cipher"
	"errors"
	"fmt"

	"github.com/opencontainers/go-digest"
	"golang.org/x/crypto/chacha20poly1305"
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
const NonceSize = chacha20poly1305.NonceSizeX

// Seal encrypts plaintext with key (XChaCha20-Poly1305) under a random nonce
// the caller supplies, and returns the nonce followed by the ciphertext.
func Seal(key, plaintext, ad, nonce []byte) ([]byte, error) {
	if len(nonce) != NonceSize {
		return nil, fmt.Errorf("nonce must be %d bytes", NonceSize)
	}
	aead, err := newAEAD(key)
	if err != nil {
		return nil, err
	}
	out := append([]byte(nil), nonce...)
	return aead.Seal(out, nonce, plaintext, ad), nil
}

// ErrSealed means a sealed value does not open with the key: it was sealed
// with another key, or changed.
var ErrSealed = errors.New("sealed value does not open with this key")

// Open decrypts what Seal returned.
func Open(key, sealed, ad []byte) ([]byte, error) {
	aead, err := newAEAD(key)
	if err != nil {
		return nil, err
	}
	if len(sealed) < NonceSize+aead.Overhead() {
		return nil, ErrSealed
	}
	out, err := aead.Open(nil, sealed[:NonceSize], sealed[NonceSize:], ad)
	if err != nil {
		return nil, ErrSealed
	}
	return out, nil
}

func newAEAD(key []byte) (cipher.AEAD, error) {
	if len(key) != KeySize {
		return nil, fmt.Errorf("key must be %d bytes", KeySize)
	}
	return chacha20poly1305.NewX(key)
}
