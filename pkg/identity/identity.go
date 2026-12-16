// Package identity manages repository identities. Hardware private keys are
// opaque: their only cryptographic operation is ECDH.
package identity

import (
	"crypto/ecdh"
	"crypto/mlkem"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"io/fs"
	"sync"

	"filippo.io/age"
	"filippo.io/age/tag"
	"filippo.io/hpke"
	hpkecrypto "filippo.io/hpke/crypto"
	hpkeecdh "filippo.io/hpke/crypto/ecdh"
)

// ErrUnavailable marks a device that cannot hold a key in any backend: no
// usable hardware (TPM, Secure Enclave) and no reachable OS keyring. Callers
// show the reason and point at `enbu doctor`; it is not an internal error.
var ErrUnavailable = errors.New("identity backend unavailable")

// ErrUninitialized means there is no saved device record for the workspace,
// not that a previously saved signing or decryption key is unreadable.
var ErrUninitialized = errors.New("device identity has not been initialized")

// UnavailableError is an ErrUnavailable that carries the reason to show.
type UnavailableError struct {
	Reason string
	Err    error // the backend's own error, if any
}

func (e *UnavailableError) Error() string        { return ErrUnavailable.Error() + ": " + e.Reason }
func (e *UnavailableError) Is(target error) bool { return target == ErrUnavailable }
func (e *UnavailableError) Unwrap() error        { return e.Err }

// unavailable reports that no backend can hold a key, for reason and, when
// the backend said why, its cause.
func unavailable(reason string, cause error) error {
	if cause != nil {
		reason += ": " + cause.Error()
	}
	return &UnavailableError{Reason: reason, Err: cause}
}

// keyringError reports a keyring that failed to store or load a key as
// unavailable. A missing entry stays fs.ErrNotExist: the key is gone, the
// keyring is not.
func keyringError(op string, err error) error {
	if errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("%s: %w", op, err)
	}
	return unavailable(op, err)
}

type Recipient interface {
	age.Recipient
	String() string
}

type Identity interface {
	age.Identity
	Recipient() Recipient
	Close() error
}

// PublicInfo describes a device's keys without any private material.
type PublicInfo struct {
	Created     bool   `json:"-"`
	Backend     string `json:"backend"`
	Algorithm   string `json:"algorithm"`
	Recipient   string `json:"recipient"`
	Device      string `json:"device,omitempty"`
	DeviceID    string `json:"device_id"`
	Fingerprint string `json:"fingerprint"`
}

// HardwareKey has deliberately no private-key export method.
type HardwareKey interface {
	hpkeecdh.KeyExchanger
	Close() error
}

// taggedIdentity unwraps age mlkem768p256tagv2 stanzas with a hardware P-256
// key paired with a software ML-KEM-768 key. Only the P-256 half is
// hardware-bound: TPMs and the Secure Enclave APIs enbu uses cannot run
// ML-KEM yet.
type taggedIdentity struct {
	mu        sync.Mutex
	key       HardwareKey
	hpke      hpke.PrivateKey
	recipient *tag.Recipient
	closed    bool
}

const (
	// Only the v2 stanza (age v1.4.0+), whose tag hashes the whole recipient,
	// is accepted: the legacy one let anyone holding a recipient brute-force
	// which files were encrypted to it from a truncated hash.
	tagStanzaType  = "mlkem768p256tagv2"
	tagStanzaLabel = "age-encryption.org/mlkem768p256tagv2"
	// The enc is the ML-KEM-768 ciphertext followed by the P-256 share.
	tagEncSize = mlkem.CiphertextSize768 + 65
)

// NewHybridHardwareIdentity pairs a hardware P-256 key with a software
// ML-KEM-768 key, given as its 64-byte seed, into a tagged hybrid identity.
// Decrypting needs both, so the file key stays out of reach of a quantum
// attacker (ML-KEM) and of anyone without the device (P-256).
func NewHybridHardwareIdentity(key HardwareKey, mlkemSeed []byte) (Identity, error) {
	pk := key.PublicKey()
	if pk == nil || pk.Curve() != ecdh.P256() {
		return nil, errors.New("hardware identity requires a P-256 public key")
	}
	dk, err := mlkem.NewDecapsulationKey768(mlkemSeed)
	if err != nil {
		return nil, fmt.Errorf("ML-KEM-768 seed: %w", err)
	}
	r, err := tag.NewHybridRecipient(append(dk.EncapsulationKey().Bytes(), pk.Bytes()...))
	if err != nil {
		return nil, err
	}
	k, err := hpke.NewHybridPrivateKey(hpkecrypto.DecapsulatorFromDecapsulationKey768(dk), key)
	if err != nil {
		return nil, err
	}
	return &taggedIdentity{key: key, hpke: k, recipient: r}, nil
}

func (i *taggedIdentity) Recipient() Recipient { return i.recipient }

func (i *taggedIdentity) Close() error {
	i.mu.Lock()
	defer i.mu.Unlock()
	if i.closed {
		return nil
	}
	i.closed = true
	return i.key.Close()
}

func (i *taggedIdentity) Unwrap(stanzas []*age.Stanza) ([]byte, error) {
	i.mu.Lock()
	defer i.mu.Unlock()
	if i.closed {
		return nil, errors.New("identity is closed")
	}
	for _, s := range stanzas {
		if s.Type != tagStanzaType {
			continue
		}
		if len(s.Args) != 2 || len(s.Body) != 32 {
			return nil, fmt.Errorf("malformed %s stanza", tagStanzaType)
		}
		hint, err := base64.RawStdEncoding.Strict().DecodeString(s.Args[0])
		if err != nil || len(hint) != 4 {
			return nil, fmt.Errorf("malformed %s hint", tagStanzaType)
		}
		enc, err := base64.RawStdEncoding.Strict().DecodeString(s.Args[1])
		if err != nil || len(enc) != tagEncSize {
			return nil, fmt.Errorf("malformed %s encapsulated key", tagStanzaType)
		}
		expected, err := i.recipient.TagV2(enc)
		if err != nil {
			return nil, err
		}
		if subtle.ConstantTimeCompare(hint, expected) != 1 {
			continue
		}
		r, err := hpke.NewRecipient(enc, i.hpke, hpke.HKDFSHA256(), hpke.ChaCha20Poly1305(), []byte(tagStanzaLabel))
		if err != nil {
			return nil, fmt.Errorf("hardware ECDH: %w", err)
		}
		fileKey, err := r.Open(nil, s.Body)
		if err != nil {
			continue
		} // A four-byte tag can collide.
		return fileKey, nil
	}
	return nil, age.ErrIncorrectIdentity
}

type hybridSoftwareIdentity struct{ *age.HybridIdentity }

func (i *hybridSoftwareIdentity) Recipient() Recipient { return i.HybridIdentity.Recipient() }
func (i *hybridSoftwareIdentity) Close() error         { return nil }

// FromHybrid wraps a software ML-KEM-768 + X25519 identity in the common
// lifecycle interface.
func FromHybrid(i *age.HybridIdentity) Identity { return &hybridSoftwareIdentity{i} }
