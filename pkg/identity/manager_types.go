package identity

import (
	"context"
	"errors"

	"github.com/enbu-net/enbu/pkg/keystore"
	"github.com/enbu-net/enbu/pkg/signing"
)

// Device holds this device's keys for one workspace: the age identity it
// decrypts with and the separate key it signs with.
type Device struct {
	Identity Identity
	Signer   signing.Signer
}

func (d *Device) Close() error {
	return errors.Join(d.Identity.Close(), d.Signer.Close())
}

// Metadata is the file that finds a device's keys again. It holds no private
// key material: a software device names its vault entry, a hardware device
// keeps the blobs only its own TPM or Secure Enclave can use.
type Metadata struct {
	Backend    string            `json:"backend"`
	Algorithm  string            `json:"algorithm"`
	Device     string            `json:"device,omitempty"`
	Recipient  string            `json:"recipient"`
	SigningKey signing.PublicKey `json:"signing_key"`
	// Reference names the vault entry of a software device.
	Reference string `json:"reference,omitempty"`
	// SealedSeed is the ML-KEM-768 seed of a hardware device followed by the
	// seed of its ML-DSA-87 signing half, sealed to its P-256 ECDH key (see
	// sealToECDH).
	SealedSeed []byte       `json:"sealed_seed,omitempty"`
	TPM        *TPMKeys     `json:"tpm,omitempty"`
	Enclave    *EnclaveKeys `json:"enclave,omitempty"`
}

// TPMKeys are the TPM blobs of a device's ECDH and signing keys, and the
// Name of the storage primary they were created under.
type TPMKeys struct {
	Parent []byte    `json:"parent"`
	ECDH   TPMObject `json:"ecdh"`
	Sign   TPMObject `json:"sign"`
}

type TPMObject struct {
	Public  []byte `json:"public"`
	Private []byte `json:"private"`
	Name    []byte `json:"name"`
}

// EnclaveKeys are the wrapped private keys of a device's Secure Enclave keys.
type EnclaveKeys struct {
	ECDH       []byte `json:"ecdh"`
	ECDHPublic []byte `json:"ecdh_public"` // uncompressed
	Sign       []byte `json:"sign"`
}

func (md *Metadata) info() PublicInfo {
	id := md.SigningKey.DeviceID()
	return PublicInfo{Backend: md.Backend, Algorithm: md.Algorithm, Recipient: md.Recipient, Device: md.Device,
		DeviceID: string(id), Fingerprint: id.Fingerprint()}
}

// softwareSecret is what a software device keeps in its vault entry.
type softwareSecret struct {
	Age     string `json:"age"`
	Signing string `json:"signing"` // hex seed of signing.NewSoftwareSigner
}

type Diagnosis struct {
	// Mode is ENBU_IDENTITY_BACKEND: auto, hardware or keyring.
	Mode string `json:"mode,omitempty"`
	// ModeError says why ENBU_IDENTITY_BACKEND names no mode; every identity
	// operation fails until it is fixed.
	ModeError        string `json:"mode_error,omitempty"`
	KeyringAvailable bool   `json:"keyring_available"`
	KeyringReason    string `json:"keyring_reason,omitempty"`
	// KeyringLocked is set when the OS keyring exists but is locked: the
	// person can unlock it, unlike a device without one.
	KeyringLocked bool   `json:"keyring_locked,omitempty"`
	Backend       string `json:"backend"`
	Device        string `json:"device,omitempty"`
	Available     bool   `json:"available"`
	Reason        string `json:"reason,omitempty"`
	// Denied is set when the hardware exists but this user may not use it,
	// such as a TPM outside the tss group. A new key then fails instead of
	// silently going to the OS keyring.
	Denied bool `json:"denied,omitempty"`
	// FallbackAvailable reports that the OS keyring can hold a software key.
	// A new key goes there only when the hardware is absent, not Denied.
	FallbackAvailable bool   `json:"fallback_available"`
	FallbackReason    string `json:"fallback_reason,omitempty"`
	// WSL is set inside WSL, where the Windows enbu.exe keeps the keys and
	// the rest of the diagnosis is the Windows side's.
	WSL *WSLStatus `json:"wsl,omitempty"`
}

// WSLStatus describes the Windows enbu.exe that WSL hands key operations to.
// Error says why it cannot be used: not found, interop disabled, or another
// version.
type WSLStatus struct {
	Exe     string `json:"exe,omitempty"`
	Version string `json:"version,omitempty"`
	Error   string `json:"error,omitempty"`
}

// HardwareBackend keeps a device's two P-256 keys, one for ECDH and one for
// signing, in a TPM or the Secure Enclave.
type HardwareBackend interface {
	Probe() Diagnosis
	// Create makes both keys and records what Load needs in md.
	Create(md *Metadata) (HardwareKey, signing.Signer, error)
	Load(md *Metadata) (HardwareKey, signing.Signer, error)
}

// Vault is where a software device keeps its private keys.
type Vault interface {
	keystore.Backend
	Probe(ctx context.Context) error
}
