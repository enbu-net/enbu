package signing

import (
	"crypto/ed25519"
	"crypto/hkdf"
	"crypto/mldsa"
	"crypto/sha512"
	"errors"
	"fmt"

	"github.com/enbu-net/enbu/pkg/secretmem"
)

// The two signing algorithms a device may hold. Each pairs ML-DSA-87 (FIPS
// 204, the CNSA 2.0 signature) with the classical key the device already has:
// Ed25519 in the OS keyring, or P-256 in a TPM or Secure Enclave, which cannot
// run ML-DSA. A signature is valid only when both halves verify, so it holds
// as long as either algorithm does.
const (
	MLDSA87Ed25519 Algorithm = "mldsa87-ed25519"
	MLDSA87P256    Algorithm = "mldsa87-p256"
)

// compositeDomain is the domain both halves sign under. The message they sign
// names the composite algorithm and the outer domain, so neither half can be
// lifted out and presented as a signature of anything else.
const compositeDomain = "enbu.composite-signature.v1"

// mldsaContext is the FIPS 204 context string of every ML-DSA half.
const mldsaContext = "enbu"

// MLDSASeedSize is the size of the seed an ML-DSA-87 key is derived from.
const MLDSASeedSize = mldsa.PrivateKeySize

var errNotComposite = errors.New("not a composite signing algorithm")

// components maps each composite algorithm to the classical algorithm it
// pairs with ML-DSA-87.
var components = map[Algorithm]Algorithm{MLDSA87Ed25519: Ed25519, MLDSA87P256: P256}

// componentOf is the classical algorithm a composite algorithm pairs with.
func componentOf(alg Algorithm) (Algorithm, bool) {
	c, ok := components[alg]
	return c, ok
}

// compositeFor is the composite algorithm a classical algorithm becomes.
func compositeFor(classical Algorithm) (Algorithm, bool) {
	for composite, c := range components {
		if c == classical {
			return composite, true
		}
	}
	return "", false
}

// split cuts a composite key into its ML-DSA-87 key and its classical key.
func (k PublicKey) split() (*mldsa.PublicKey, PublicKey, error) {
	classical, ok := componentOf(k.Alg)
	if !ok {
		return nil, PublicKey{}, fmt.Errorf("%w: unsupported algorithm %q", ErrInvalidKey, k.Alg)
	}
	if len(k.Bytes) <= mldsa.MLDSA87PublicKeySize {
		return nil, PublicKey{}, fmt.Errorf("%w: composite key is too short", ErrInvalidKey)
	}
	pq, err := mldsa.NewPublicKey(mldsa.MLDSA87(), k.Bytes[:mldsa.MLDSA87PublicKeySize])
	if err != nil {
		return nil, PublicKey{}, fmt.Errorf("%w: %w", ErrInvalidKey, err)
	}
	c := PublicKey{Alg: classical, Bytes: k.Bytes[mldsa.MLDSA87PublicKeySize:]}
	if err := c.validateComponent(); err != nil {
		return nil, PublicKey{}, err
	}
	return pq, c, nil
}

// compositeMessage is what both halves sign for alg, domain and body. alg and
// domain hold no NUL byte, so no two inputs share it.
func compositeMessage(alg Algorithm, domain string, body []byte) []byte {
	m := make([]byte, 0, len(alg)+len(domain)+2+len(body))
	m = append(m, alg...)
	m = append(m, 0)
	m = append(m, domain...)
	m = append(m, 0)
	return append(m, body...)
}

// VerifyComponent checks a classical Ed25519 or P-256 signature of body
// under domain on its own. Hardware backends use it to check what their
// hardware returned before it becomes the classical half of a composite.
func VerifyComponent(pk PublicKey, domain string, body, sig []byte) error {
	if err := pk.validateComponent(); err != nil {
		return err
	}
	if err := ValidateDomain(domain); err != nil {
		return err
	}
	return verifyComponent(pk, Message(domain, body), sig)
}

func verifyComposite(pk PublicKey, domain string, body, sig []byte) error {
	pq, classical, err := pk.split()
	if err != nil {
		return err
	}
	if len(sig) <= mldsa.MLDSA87SignatureSize {
		return ErrInvalidSignature
	}
	inner := compositeMessage(pk.Alg, domain, body)
	if mldsa.Verify(pq, Message(compositeDomain, inner), sig[:mldsa.MLDSA87SignatureSize], &mldsa.Options{Context: mldsaContext}) != nil {
		return ErrInvalidSignature
	}
	return verifyComponent(classical, Message(compositeDomain, inner), sig[mldsa.MLDSA87SignatureSize:])
}

type compositeSigner struct {
	pq        *mldsa.PrivateKey
	classical Signer
	public    PublicKey
}

// NewCompositeSigner pairs an ML-DSA-87 key, derived from seed, with a
// classical Ed25519 or P-256 signer. The composite owns the classical signer
// and closes it.
func NewCompositeSigner(seed []byte, classical Signer) (Signer, error) {
	if classical == nil {
		return nil, fmt.Errorf("%w: no classical signer", ErrInvalidKey)
	}
	c := classical.Public()
	alg, ok := compositeFor(c.Alg)
	if !ok {
		return nil, fmt.Errorf("%w: %w", ErrInvalidKey, errNotComposite)
	}
	if err := c.validateComponent(); err != nil {
		return nil, err
	}
	pq, err := secretmem.Run(func() (*mldsa.PrivateKey, error) { return mldsa.NewPrivateKey(mldsa.MLDSA87(), seed) })
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrInvalidKey, err)
	}
	key := append(pq.PublicKey().Bytes(), c.Bytes...)
	return &compositeSigner{pq: pq, classical: classical, public: PublicKey{Alg: alg, Bytes: key}}, nil
}

func (s *compositeSigner) Public() PublicKey {
	return PublicKey{Alg: s.public.Alg, Bytes: append([]byte(nil), s.public.Bytes...)}
}

// Sign returns the ML-DSA-87 signature followed by the classical one. ML-DSA
// signs deterministically, so equal inputs give equal signatures, as Ed25519
// does.
func (s *compositeSigner) Sign(domain string, body []byte) ([]byte, error) {
	if err := ValidateDomain(domain); err != nil {
		return nil, err
	}
	inner := compositeMessage(s.public.Alg, domain, body)
	pq, err := secretmem.Run(func() ([]byte, error) {
		return s.pq.SignDeterministic(Message(compositeDomain, inner), &mldsa.Options{Context: mldsaContext})
	})
	if err != nil {
		return nil, err
	}
	classical, err := s.classical.Sign(compositeDomain, inner)
	if err != nil {
		return nil, err
	}
	return append(pq, classical...), nil
}

func (s *compositeSigner) Close() error { return s.classical.Close() }

// SoftwareSeedSize is the size of the one seed a software device key is
// derived from.
const SoftwareSeedSize = 32

// softwareKeyInfo separates the halves derived from a software seed.
const softwareKeyInfo = "enbu.software-signing-key.v1"

// NewSoftwareSigner derives a composite ML-DSA-87 + Ed25519 key from one
// seed, so a software device keeps a single secret for signing.
func NewSoftwareSigner(seed []byte) (Signer, error) {
	if len(seed) != SoftwareSeedSize {
		return nil, fmt.Errorf("%w: software signing seed must be %d bytes", ErrInvalidKey, SoftwareSeedSize)
	}
	return secretmem.Run(func() (Signer, error) {
		okm, err := hkdf.Key(sha512.New384, seed, nil, softwareKeyInfo, ed25519.SeedSize+MLDSASeedSize)
		if err != nil {
			return nil, err
		}
		defer clear(okm)
		return NewCompositeSigner(okm[ed25519.SeedSize:], NewEd25519Signer(ed25519.NewKeyFromSeed(okm[:ed25519.SeedSize])))
	})
}
