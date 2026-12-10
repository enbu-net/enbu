//go:build darwin

package identity

import (
	"bytes"
	"crypto/ecdh"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/enbu-net/enbu/pkg/clock"
	"github.com/enbu-net/enbu/pkg/signing"
)

type enclaveBackend struct{ Clock clock.Clock }

func (b *enclaveBackend) clock() clock.Clock {
	if b.Clock != nil {
		return b.Clock
	}
	return clock.New()
}

// enclaveTokenObject is the key attribute that carries a Secure Enclave key's
// wrapped private key, the same blob CryptoKit calls dataRepresentation. Apple
// does not name it in the public headers. Passing it back to SecKeyCreateWithData
// restores the key; without it the Secure Enclave silently makes a new one, so
// every restore is checked against the expected public key.
const enclaveTokenObject = "toid"

// nativeCallTimeout bounds a Secure Enclave key creation or restore. They take
// milliseconds; a real Secure Enclave was seen to block indefinitely on some
// malformed wrapped keys and afterwards on every key creation, so enbu must not
// hang with it.
const nativeCallTimeout = 15 * time.Second

func (b *enclaveBackend) Probe() Diagnosis {
	d := Diagnosis{Backend: "secure-enclave", Device: "Secure Enclave"}
	k, blob, err := b.generate()
	if err != nil {
		d.Reason = err.Error()
		return d
	}
	defer func() { _ = k.Close() }()
	if !k.api.keySupported(k.ref, 4, k.api.constant("kSecKeyAlgorithmECDHKeyExchangeStandard")) {
		d.Reason = "Secure Enclave does not support P-256 ECDH"
		return d
	}
	// A key that cannot be restored from its blob would be lost when enbu
	// exits, so the probe checks the whole round trip before any identity is
	// created. Nothing is written to the Keychain or the disk.
	restored, err := b.restore(blob, samePoint(k.pk.Bytes()))
	if err != nil {
		d.Reason = err.Error()
		return d
	}
	_ = restored.Close()
	d.Available = true
	return d
}

// generate creates a Secure Enclave P-256 key and returns it with its wrapped
// private key. The key is not stored in the Keychain: the data-protection
// Keychain needs a provisioning profile that a standalone or ad-hoc signed
// executable cannot carry, and the wrapped key is useless off this Mac.
func (b *enclaveBackend) generate() (*enclaveKey, []byte, error) {
	a, err := loadSecurity()
	if err != nil {
		return nil, nil, err
	}
	var nativeErr uintptr
	access := a.accessCreate(0, a.constant("kSecAttrAccessibleWhenUnlockedThisDeviceOnly"), 1<<30, &nativeErr) // kSecAccessControlPrivateKeyUsage
	if access == 0 {
		return nil, nil, a.nativeError(nativeErr, "access control")
	}
	// The dictionaries retain their values, so everything but attrs is
	// released as soon as it is stored; attrs belongs to the call below.
	priv := a.dictionary()
	a.set(priv, "kSecAttrAccessControl", access)
	a.release(access)
	a.set(priv, "kSecAttrIsPermanent", a.constant("kCFBooleanFalse"))
	attrs := a.dictionary()
	a.set(attrs, "kSecPrivateKeyAttrs", priv)
	a.release(priv)
	a.set(attrs, "kSecAttrTokenID", a.constant("kSecAttrTokenIDSecureEnclave"))
	a.set(attrs, "kSecAttrKeyType", a.constant("kSecAttrKeyTypeECSECPrimeRandom"))
	size := int32(256)
	n := a.numberCreate(0, 3, &size) // kCFNumberSInt32Type
	a.set(attrs, "kSecAttrKeySizeInBits", n)
	a.release(n)
	ref, nativeErr, err := callWithTimeout(b.clock(), nativeCallTimeout, func() (uintptr, uintptr) {
		var nativeErr uintptr
		ref := a.keyCreate(attrs, &nativeErr)
		a.release(attrs)
		return ref, nativeErr
	}, a.releaseResult)
	if err != nil {
		return nil, nil, fmt.Errorf("Secure Enclave key creation: %w (the Secure Enclave may need a restart of the Mac)", err)
	}
	if ref == 0 {
		return nil, nil, a.nativeError(nativeErr, "Secure Enclave key creation")
	}
	blob, err := a.tokenObject(ref)
	if err != nil {
		a.release(ref)
		return nil, nil, err
	}
	k, err := a.wrapKey(ref)
	if err != nil {
		return nil, nil, err
	}
	return k, blob, nil
}

// samePoint matches an uncompressed P-256 public key.
func samePoint(want []byte) func([]byte) bool {
	return func(got []byte) bool { return bytes.Equal(got, want) }
}

// restore rebuilds a Secure Enclave key from its wrapped private key and
// refuses it unless expected accepts its uncompressed public key. The blob is
// not authenticated as a whole (the Secure Enclave ignores some of its bytes),
// so the public-key check is what binds it to the identity.
func (b *enclaveBackend) restore(blob []byte, expected func([]byte) bool) (*enclaveKey, error) {
	if len(blob) == 0 {
		return nil, errors.New("missing Secure Enclave key data")
	}
	a, err := loadSecurity()
	if err != nil {
		return nil, err
	}
	attrs := a.dictionary()
	a.set(attrs, "kSecAttrTokenID", a.constant("kSecAttrTokenIDSecureEnclave"))
	a.set(attrs, "kSecAttrKeyType", a.constant("kSecAttrKeyTypeECSECPrimeRandom"))
	a.set(attrs, "kSecAttrKeyClass", a.constant("kSecAttrKeyClassPrivate"))
	name := a.stringCreate(0, enclaveTokenObject, 0x08000100)
	if name == 0 {
		a.release(attrs)
		return nil, errors.New("CFString creation failed")
	}
	d := a.data(blob)
	a.dictSet(attrs, name, d)
	// The inputs belong to the call: if it outlives the timeout, the late
	// return releases them together with its result.
	ref, nativeErr, err := callWithTimeout(b.clock(), nativeCallTimeout, func() (uintptr, uintptr) {
		var nativeErr uintptr
		ref := a.keyWithData(d, attrs, &nativeErr)
		a.release(d)
		a.release(name)
		a.release(attrs)
		return ref, nativeErr
	}, a.releaseResult)
	if err != nil {
		return nil, fmt.Errorf("Secure Enclave key restore: %w", err)
	}
	if ref == 0 {
		return nil, a.nativeError(nativeErr, "Secure Enclave key restore")
	}
	if _, err := a.tokenObject(ref); err != nil {
		a.release(ref)
		return nil, err
	}
	k, err := a.wrapKey(ref)
	if err != nil {
		return nil, err
	}
	if !expected(k.pk.Bytes()) {
		_ = k.Close()
		return nil, errors.New("Secure Enclave key data does not match the saved public key (was this identity created on another Mac?)")
	}
	return k, nil
}

// Create makes the ECDH and signing keys, two Secure Enclave keys made the
// same way and used only through key exchange and signing respectively.
func (b *enclaveBackend) Create(md *Metadata) (HardwareKey, signing.Signer, error) {
	key, ecdhBlob, err := b.generate()
	if err != nil {
		return nil, nil, err
	}
	sk, signBlob, err := b.generate()
	if err != nil {
		_ = key.Close()
		return nil, nil, err
	}
	signer, err := newEnclaveSigner(sk)
	if err != nil {
		_ = key.Close()
		_ = sk.Close()
		return nil, nil, err
	}
	md.Backend, md.Device = "secure-enclave", "Secure Enclave"
	md.Enclave = &EnclaveKeys{ECDH: ecdhBlob, ECDHPublic: key.pk.Bytes(), Sign: signBlob}
	return key, signer, nil
}

// Load restores both keys and checks each against its saved public key.
func (b *enclaveBackend) Load(md *Metadata) (HardwareKey, signing.Signer, error) {
	if md.Backend != "secure-enclave" || md.Enclave == nil {
		return nil, nil, errors.New("invalid Secure Enclave metadata")
	}
	key, err := b.restore(md.Enclave.ECDH, samePoint(md.Enclave.ECDHPublic))
	if err != nil {
		return nil, nil, err
	}
	// The signing key is saved compressed, the form DeviceIDs are made of.
	sk, err := b.restore(md.Enclave.Sign, func(point []byte) bool {
		pk, err := signing.P256FromUncompressed(point)
		return err == nil && pk.Equal(md.SigningKey)
	})
	if err != nil {
		_ = key.Close()
		return nil, nil, err
	}
	signer, err := newEnclaveSigner(sk)
	if err != nil {
		_ = key.Close()
		_ = sk.Close()
		return nil, nil, err
	}
	return key, signer, nil
}

type enclaveKey struct {
	mu  sync.Mutex
	api *securityAPI
	ref uintptr
	pk  *ecdh.PublicKey
}

func (k *enclaveKey) PublicKey() *ecdh.PublicKey { return k.pk }
func (k *enclaveKey) Curve() ecdh.Curve          { return ecdh.P256() }
func (k *enclaveKey) Close() error {
	k.mu.Lock()
	defer k.mu.Unlock()
	if k.ref != 0 {
		k.api.release(k.ref)
		k.ref = 0
	}
	return nil
}
func (k *enclaveKey) ECDH(peer *ecdh.PublicKey) ([]byte, error) {
	k.mu.Lock()
	defer k.mu.Unlock()
	if k.ref == 0 {
		return nil, errors.New("Secure Enclave key is closed")
	}
	if peer.Curve() != ecdh.P256() {
		return nil, errors.New("ECDH peer must use P-256")
	}
	a := k.api
	d := a.data(peer.Bytes())
	defer a.release(d)
	attrs := a.dictionary()
	defer a.release(attrs)
	a.set(attrs, "kSecAttrKeyType", a.constant("kSecAttrKeyTypeECSECPrimeRandom"))
	a.set(attrs, "kSecAttrKeyClass", a.constant("kSecAttrKeyClassPublic"))
	var nativeErr uintptr
	pub := a.keyWithData(d, attrs, &nativeErr)
	if pub == 0 {
		return nil, a.nativeError(nativeErr, "ECDH peer import")
	}
	defer a.release(pub)
	params := a.dictionary()
	defer a.release(params)
	result := a.keyExchange(k.ref, a.constant("kSecKeyAlgorithmECDHKeyExchangeStandard"), pub, params, &nativeErr)
	if result == 0 {
		return nil, a.nativeError(nativeErr, "ECDH")
	}
	defer a.release(result)
	out := a.bytes(result)
	if len(out) != 32 {
		return nil, errors.New("invalid Secure Enclave ECDH response")
	}
	return out, nil
}
