package identity

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"sync"

	"github.com/enbu-net/enbu/pkg/clock"
	"github.com/google/go-tpm/tpm2"
	"github.com/google/go-tpm/tpm2/transport"
)

// TPMBackend shares all commands across platforms; only Open differs.
type TPMBackend struct {
	Open   func() (transport.TPMCloser, error)
	Device string

	mu   sync.Mutex
	conn *tpmConn // shared by the loaded keys; nil when none is loaded

	// plainSessions turns parameter encryption off. Only tests set it: the
	// virtual TPM they use computes the HMAC of an encrypted command wrongly.
	plainSessions bool
}

func ecdhTemplate() (tpm2.TPMTPublic, error) {
	p, err := tpm2.NewPolicyCalculator(tpm2.TPMAlgSHA256)
	if err != nil {
		return tpm2.TPMTPublic{}, err
	}
	if err := (tpm2.PolicyCommandCode{Code: tpm2.TPMCCECDHZGen}).Update(p); err != nil {
		return tpm2.TPMTPublic{}, err
	}
	// The key has an empty authValue, but without PolicyAuthValue the TPM and
	// go-tpm disagree on the policy session's HMAC key.
	if err := (tpm2.PolicyAuthValue{}).Update(p); err != nil {
		return tpm2.TPMTPublic{}, err
	}
	return tpm2.TPMTPublic{
		Type: tpm2.TPMAlgECC, NameAlg: tpm2.TPMAlgSHA256,
		ObjectAttributes: tpm2.TPMAObject{FixedTPM: true, FixedParent: true, SensitiveDataOrigin: true,
			UserWithAuth: false, AdminWithPolicy: true, NoDA: true, Decrypt: true, SignEncrypt: false},
		AuthPolicy: tpm2.TPM2BDigest{Buffer: p.Hash().Digest},
		Parameters: tpm2.NewTPMUPublicParms(tpm2.TPMAlgECC, &tpm2.TPMSECCParms{
			Symmetric: tpm2.TPMTSymDefObject{Algorithm: tpm2.TPMAlgNull},
			Scheme:    tpm2.TPMTECCScheme{Scheme: tpm2.TPMAlgECDH, Details: tpm2.NewTPMUAsymScheme(tpm2.TPMAlgECDH, &tpm2.TPMSKeySchemeECDH{HashAlg: tpm2.TPMAlgSHA256})},
			CurveID:   tpm2.TPMECCNistP256, KDF: tpm2.TPMTKDFScheme{Scheme: tpm2.TPMAlgNull},
		}),
		Unique: tpm2.NewTPMUPublicID(tpm2.TPMAlgECC, &tpm2.TPMSECCPoint{}),
	}, nil
}

// SystemTPM returns the native TPM transport when the platform supports it.
func SystemTPM() *TPMBackend {
	b, _ := platformHardware(clock.New()).(*TPMBackend)
	return b
}

// ErrTPMUnsupported indicates that the TPM cannot provide the required ECDH.
var ErrTPMUnsupported = errors.New("TPM does not support the required P-256 ECDH parameters")

// ErrTPMParentChanged indicates that the current storage primary cannot open the saved keys.
var ErrTPMParentChanged = errors.New("TPM storage primary does not match the one this key was created under")

// ErrTPMObjectInvalid indicates malformed TPM object metadata.
var ErrTPMObjectInvalid = errors.New("invalid TPM object metadata")

func (b *TPMBackend) Probe() Diagnosis {
	d := Diagnosis{Backend: backendTPM, Device: b.Device}
	if err := b.ProbeECDH(); err != nil {
		d.Reason = err.Error()
		d.Denied = errors.Is(err, fs.ErrPermission)
	} else {
		d.Available = true
	}
	return d
}

// ProbeECDH checks capability without creating a key or storage primary.
func (b *TPMBackend) ProbeECDH() error {
	t, err := b.Open()
	if err != nil {
		return err
	}
	defer func() { _ = t.Close() }()
	pub, err := ecdhTemplate()
	if err != nil {
		return err
	}
	for _, template := range []tpm2.TPMTPublic{pub, tpm2.ECCSRKTemplate} {
		_, err := (tpm2.TestParms{Parameters: tpm2.TPMTPublicParms{Type: template.Type, Parameters: template.Parameters}}).Execute(t)
		if err != nil {
			switch {
			case errors.Is(err, tpm2.TPMRCScheme), errors.Is(err, tpm2.TPMRCCurve),
				errors.Is(err, tpm2.TPMRCHash), errors.Is(err, tpm2.TPMRCType),
				errors.Is(err, tpm2.TPMRCSymmetric), errors.Is(err, tpm2.TPMRCKeySize),
				errors.Is(err, tpm2.TPMRCMode), errors.Is(err, tpm2.TPMRCKDF):
				return fmt.Errorf("%w: %w", ErrTPMUnsupported, err)
			}
			return err
		}
	}
	rsp, err := (tpm2.GetCapability{Capability: tpm2.TPMCapCommands, Property: uint32(tpm2.TPMCCECDHZGen), PropertyCount: 1}).Execute(t)
	if err != nil {
		return err
	}
	commands, err := rsp.CapabilityData.Data.Command()
	if err != nil {
		return err
	}
	if len(commands.CommandAttributes) == 0 || uint32(commands.CommandAttributes[0].CommandIndex) != uint32(tpm2.TPMCCECDHZGen) {
		return ErrTPMUnsupported
	}
	return nil
}

// tpmConn is one TPM connection and its storage primary, shared by every key
// a backend has loaded. Creating the primary is the slowest command enbu sends
// (a key generation, which takes a firmware TPM tens to hundreds of
// milliseconds), and opening the TPM has its own cost through Windows TBS, so
// one operation that loads the identity, its sealed ML-KEM seed, the retained
// identities and the signing key opens the TPM and creates the primary once.
type tpmConn struct {
	// mu serializes commands: a policy session spans several of them.
	mu     sync.Mutex
	t      transport.TPMCloser
	handle tpm2.TPMHandle
	name   tpm2.TPM2BName
	public tpm2.TPMTPublic
	refs   int // guarded by TPMBackend.mu
	plain  bool
}

// parentAuth authorizes a command with the storage primary as its parent.
func (c *tpmConn) parentAuth() tpm2.AuthHandle {
	return tpm2.AuthHandle{Handle: c.handle, Name: c.name, Auth: tpm2.HMAC(tpm2.TPMAlgSHA256, 16)}
}

// sessionOpts salts a session to the primary and adds the parameter
// encryption encrypt asks for: the session key, and so the parameters, are
// unknown to anyone watching the bus between enbu and the TPM.
func (c *tpmConn) sessionOpts(encrypt tpm2.AuthOption) []tpm2.AuthOption {
	opts := []tpm2.AuthOption{tpm2.Salted(c.handle, c.public)}
	if !c.plain {
		opts = append(opts, encrypt)
	}
	return opts
}

// acquire returns the shared connection, opening the TPM and creating the
// primary when no key holds it. Every acquire is paired with a release.
func (b *TPMBackend) acquire() (*tpmConn, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.conn != nil {
		b.conn.refs++
		return b.conn, nil
	}
	t, err := b.Open()
	if err != nil {
		return nil, err
	}
	p, err := (tpm2.CreatePrimary{PrimaryHandle: tpm2.AuthHandle{Handle: tpm2.TPMRHOwner, Auth: tpm2.HMAC(tpm2.TPMAlgSHA256, 16)}, InPublic: tpm2.New2B(tpm2.ECCSRKTemplate)}).Execute(t)
	if err != nil {
		_ = t.Close()
		return nil, fmt.Errorf("creating TPM storage primary: %w", err)
	}
	public, err := p.OutPublic.Contents()
	if err == nil {
		err = verifyPrimary(public, p.Name)
	}
	if err != nil {
		_ = flush(t, p.ObjectHandle)
		_ = t.Close()
		return nil, err
	}
	b.conn = &tpmConn{t: t, handle: p.ObjectHandle, name: p.Name, public: *public, refs: 1, plain: b.plainSessions}
	return b.conn, nil
}

// verifyPrimary binds the Name and the public area CreatePrimary returned.
// Sessions are salted to the public key while the pin compares the Name, so a
// response that pairs the genuine Name with another public key must be
// refused: the Name has to be the hash of the public area, and the public area
// has to be the storage template enbu asked for.
func verifyPrimary(public *tpm2.TPMTPublic, reported tpm2.TPM2BName) error {
	expected := tpm2.ECCSRKTemplate
	expected.Unique = public.Unique
	if !bytes.Equal(tpm2.Marshal(expected), tpm2.Marshal(*public)) {
		return errors.New("TPM storage primary does not match the storage template")
	}
	name, err := tpm2.ObjectName(public)
	if err != nil {
		return err
	}
	if !bytes.Equal(name.Buffer, reported.Buffer) {
		return errors.New("TPM storage primary Name does not match its public area")
	}
	return nil
}

// release drops one reference. The last one flushes the primary and closes
// the TPM, so a closed backend holds no TPM resources.
func (b *TPMBackend) release(c *tpmConn) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	c.refs--
	if c.refs > 0 {
		return nil
	}
	if b.conn == c {
		b.conn = nil
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return errors.Join(flush(c.t, c.handle), c.t.Close())
}

// checkParent compares the primary with the Name pinned when the key was
// created. The primary is derived from the TPM's storage seed, so its Name
// only changes when the TPM is cleared; a different Name means another TPM, or
// something between enbu and the TPM, answered, and salting a session to it
// would hand that party the session key. A key without a pin is refused too:
// it would be salted to whatever primary answered.
func checkParent(c *tpmConn, pinned []byte) error {
	if len(pinned) == 0 {
		return errors.New("TPM key metadata does not pin its storage primary; create a new identity")
	}
	if !bytes.Equal(c.name.Buffer, pinned) {
		return ErrTPMParentChanged
	}
	return nil
}

func flush(t transport.TPM, handle tpm2.TPMHandle) error {
	_, err := (tpm2.FlushContext{FlushHandle: handle}).Execute(t)
	return err
}
