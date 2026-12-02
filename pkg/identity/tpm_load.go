package identity

import (
	"bytes"
	"crypto/ecdh"
	"errors"
	"fmt"
	"math/big"

	"github.com/enbu-net/enbu/pkg/signing"
	"github.com/google/go-tpm/tpm2"
)

// Create makes the ECDH and signing keys under the storage primary.
func (b *TPMBackend) Create(md *Metadata) (HardwareKey, signing.Signer, error) {
	c, err := b.acquire()
	if err != nil {
		return nil, nil, err
	}
	// Load takes its own references, so this one only spans the creation.
	defer func() { _ = b.release(c) }()
	ecdhPub, err := ecdhTemplate()
	if err != nil {
		return nil, nil, err
	}
	keys := &TPMKeys{Parent: c.name.Buffer}
	if keys.ECDH, err = c.create(ecdhPub); err != nil {
		return nil, nil, fmt.Errorf("creating TPM ECDH key: %w", err)
	}
	if keys.Sign, err = c.create(signTemplate()); err != nil {
		return nil, nil, fmt.Errorf("creating TPM signing key: %w", err)
	}
	md.Backend, md.Device, md.TPM = backendTPM, b.Device, keys
	return b.Load(md)
}

func (c *tpmConn) create(template tpm2.TPMTPublic) (TPMObject, error) {
	c.mu.Lock()
	created, err := (tpm2.Create{ParentHandle: c.parentAuth(), InPublic: tpm2.New2B(template)}).Execute(c.t)
	c.mu.Unlock()
	if err != nil {
		return TPMObject{}, err
	}
	pub, err := created.OutPublic.Contents()
	if err != nil {
		return TPMObject{}, err
	}
	name, err := tpm2.ObjectName(pub)
	if err != nil {
		return TPMObject{}, err
	}
	return TPMObject{Public: tpm2.Marshal(created.OutPublic), Private: tpm2.Marshal(created.OutPrivate), Name: name.Buffer}, nil
}

// Load loads both keys. Each holds a reference to the shared connection.
func (b *TPMBackend) Load(md *Metadata) (HardwareKey, signing.Signer, error) {
	if md.Backend != backendTPM || md.TPM == nil {
		return nil, nil, errors.New("invalid TPM backend metadata")
	}
	key, err := b.LoadECDH(md.TPM.Parent, md.TPM.ECDH)
	if err != nil {
		return nil, nil, err
	}
	s, err := b.load(md.TPM.Parent, md.TPM.Sign, signTemplate())
	if err != nil {
		_ = key.Close()
		return nil, nil, fmt.Errorf("loading TPM signing key: %w", err)
	}
	signer := &tpmSigner{loaded: s}
	pk, err := tpm2.ECDHPub(s.parms, s.point)
	if err == nil {
		signer.pk, err = signing.P256FromUncompressed(pk.Bytes())
	}
	if err != nil {
		_ = key.Close()
		_ = signer.Close()
		return nil, nil, err
	}
	return key, signer, nil
}

// CreateECDH creates a dedicated, non-exportable P-256 key under the TPM's
// storage primary and returns the pinned parent Name and reloadable blobs.
func (b *TPMBackend) CreateECDH() (parent []byte, obj TPMObject, key HardwareKey, err error) {
	template, err := ecdhTemplate()
	if err != nil {
		return nil, TPMObject{}, nil, err
	}
	c, err := b.acquire()
	if err != nil {
		return nil, TPMObject{}, nil, err
	}
	defer func() { _ = b.release(c) }()
	obj, err = c.create(template)
	if err != nil {
		return nil, TPMObject{}, nil, err
	}
	parent = c.name.Buffer
	key, err = b.LoadECDH(parent, obj)
	return parent, obj, key, err
}

// LoadECDH validates the template, object Name, and parent pin before loading.
func (b *TPMBackend) LoadECDH(parent []byte, obj TPMObject) (HardwareKey, error) {
	template, err := ecdhTemplate()
	if err != nil {
		return nil, err
	}
	k, err := b.load(parent, obj, template)
	if err != nil {
		return nil, fmt.Errorf("loading TPM ECDH key: %w", err)
	}
	pk, err := tpm2.ECDHPub(k.parms, k.point)
	if err != nil {
		_ = k.close()
		return nil, fmt.Errorf("%w: %w", ErrTPMObjectInvalid, err)
	}
	return &tpmKey{loaded: k, pk: pk}, nil
}

// loaded is a TPM object loaded under the shared storage primary.
type loaded struct {
	b      *TPMBackend
	c      *tpmConn
	handle tpm2.TPMHandle
	name   tpm2.TPM2BName
	parms  *tpm2.TPMSECCParms
	point  *tpm2.TPMSECCPoint
	closed bool // guarded by c.mu
}

// load checks obj against template, so a key made for another use (the
// signing key as the ECDH key, say) or with other attributes is refused, and
// loads it. The Name in obj is unauthenticated metadata: comparing it catches
// edits to the public blob, while the TPM's own Load, which checks the private
// blob against the parent's seed, is what really guards the key.
func (b *TPMBackend) load(parent []byte, obj TPMObject, template tpm2.TPMTPublic) (*loaded, error) {
	public, err := tpm2.Unmarshal[tpm2.TPM2BPublic](obj.Public)
	if err != nil {
		return nil, fmt.Errorf("%w: public blob: %w", ErrTPMObjectInvalid, err)
	}
	private, err := tpm2.Unmarshal[tpm2.TPM2BPrivate](obj.Private)
	if err != nil {
		return nil, fmt.Errorf("%w: private blob: %w", ErrTPMObjectInvalid, err)
	}
	pub, err := public.Contents()
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrTPMObjectInvalid, err)
	}
	expected := template
	expected.Unique = pub.Unique
	if !bytes.Equal(tpm2.Marshal(expected), tpm2.Marshal(*pub)) {
		return nil, fmt.Errorf("%w: TPM key does not match its template", ErrTPMObjectInvalid)
	}
	name, err := tpm2.ObjectName(pub)
	if err != nil || !bytes.Equal(name.Buffer, obj.Name) {
		return nil, fmt.Errorf("%w: TPM object Name mismatch", ErrTPMObjectInvalid)
	}
	parms, err := pub.Parameters.ECCDetail()
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrTPMObjectInvalid, err)
	}
	point, err := pub.Unique.ECC()
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrTPMObjectInvalid, err)
	}
	c, err := b.acquire()
	if err != nil {
		return nil, err
	}
	if err := checkParent(c, parent); err != nil {
		_ = b.release(c)
		return nil, err
	}
	c.mu.Lock()
	rsp, err := (tpm2.Load{ParentHandle: c.parentAuth(), InPublic: *public, InPrivate: *private}).Execute(c.t)
	c.mu.Unlock()
	if err != nil {
		_ = b.release(c)
		return nil, fmt.Errorf("loading TPM blob: %w", err)
	}
	l := &loaded{b: b, c: c, handle: rsp.ObjectHandle, name: rsp.Name, parms: parms, point: point}
	if !bytes.Equal(rsp.Name.Buffer, obj.Name) {
		_ = l.close()
		return nil, fmt.Errorf("%w: loaded TPM object Name mismatch", ErrTPMObjectInvalid)
	}
	return l, nil
}

func (l *loaded) close() error {
	l.c.mu.Lock()
	if l.closed {
		l.c.mu.Unlock()
		return nil
	}
	l.closed = true
	err := flush(l.c.t, l.handle)
	l.c.mu.Unlock()
	return errors.Join(err, l.b.release(l.c))
}

type tpmKey struct {
	*loaded
	pk *ecdh.PublicKey
}

func (k *tpmKey) PublicKey() *ecdh.PublicKey { return k.pk }

func (k *tpmKey) Curve() ecdh.Curve { return ecdh.P256() }

func (k *tpmKey) ECDH(peer *ecdh.PublicKey) ([]byte, error) {
	if peer.Curve() != ecdh.P256() {
		return nil, errors.New("ECDH peer must use P-256")
	}
	c := k.c
	c.mu.Lock()
	defer c.mu.Unlock()
	if k.closed {
		return nil, errors.New("TPM key is closed")
	}
	b := peer.Bytes()
	// The session is salted to the primary and encrypts the response, so the
	// shared secret does not cross the bus in the clear.
	policy, closeSession, err := tpm2.PolicySession(c.t, tpm2.TPMAlgSHA256, 16,
		c.sessionOpts(tpm2.AESEncryption(128, tpm2.EncryptOut))...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = closeSession() }()
	if _, err := (tpm2.PolicyCommandCode{PolicySession: policy.Handle(), Code: tpm2.TPMCCECDHZGen}).Execute(c.t); err != nil {
		return nil, err
	}
	if _, err := (tpm2.PolicyAuthValue{PolicySession: policy.Handle()}).Execute(c.t); err != nil {
		return nil, err
	}
	rsp, err := (tpm2.ECDHZGen{KeyHandle: tpm2.AuthHandle{Handle: k.handle, Name: k.name, Auth: policy},
		InPoint: tpm2.New2B(tpm2.TPMSECCPoint{X: tpm2.TPM2BECCParameter{Buffer: b[1:33]}, Y: tpm2.TPM2BECCParameter{Buffer: b[33:]}})}).Execute(c.t)
	if err != nil {
		return nil, err
	}
	p, err := rsp.OutPoint.Contents()
	if err != nil {
		return nil, err
	}
	if len(p.X.Buffer) > 32 {
		return nil, errors.New("invalid TPM ECDH response")
	}
	return new(big.Int).SetBytes(p.X.Buffer).FillBytes(make([]byte, 32)), nil
}

func (k *tpmKey) Close() error { return k.close() }
