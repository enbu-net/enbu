package repository

import (
	"bytes"
	"crypto/rand"
	"slices"

	agefile "filippo.io/age"
	"github.com/enbu-net/enbu/pkg/age"
	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/signing"
)

const keysKind = "enbu.keys"
const readerKind = "enbu.reader"

// Reader binds a verified Control principal to its device's age recipient.
type Reader struct {
	Device    artifact.Digest
	Recipient string
}

// KeyPlan is derived from the verified Control transition. Parents and readers
// are unique and sorted by ID. Genesis uses an empty parent array.
type KeyPlan struct {
	Workspace artifact.ID
	Scope     artifact.ID
	Parents   []artifact.Digest
	Readers   []Reader
}

type wrap struct {
	_      struct{} `cbor:",toarray"`
	Device artifact.Digest
	File   []byte
}
type keys struct {
	_         struct{} `cbor:",toarray"`
	Kind      string
	Version   uint64
	Workspace artifact.ID
	Scope     artifact.ID
	Epoch     artifact.ID
	Recipient string
	Parents   []artifact.Digest
	Author    artifact.Digest
	Wraps     []wrap
}
type wrappedKey struct {
	_         struct{} `cbor:",toarray"`
	Kind      string
	Version   uint64
	Workspace artifact.ID
	Scope     artifact.ID
	Epoch     artifact.ID
	Recipient artifact.Digest
	Identity  string
}

func (p *KeyPlan) valid(author artifact.Digest) bool {
	if p.Parents == nil || len(p.Parents) > 4096 || len(p.Readers) == 0 || len(p.Readers) > 4096 {
		return false
	}
	for i := 1; i < len(p.Parents); i++ {
		if bytes.Compare(p.Parents[i-1][:], p.Parents[i][:]) >= 0 {
			return false
		}
	}
	member := false
	for i, r := range p.Readers {
		if r.Recipient == "" || i > 0 && bytes.Compare(p.Readers[i-1].Device[:], r.Device[:]) >= 0 {
			return false
		}
		if r.Device == author {
			member = true
		}
	}
	return member
}

// Rotate generates a fresh hybrid identity and wraps it for precisely the
// planned readers. Admission and revocation both use this operation.
func (p *KeyPlan) Rotate(manager signing.Signer) ([]byte, artifact.Digest, error) {
	author, err := authorID(manager.Public())
	if err != nil {
		return nil, artifact.Digest{}, err
	}
	if !p.valid(author) {
		return nil, artifact.Digest{}, artifact.ErrInvalid
	}
	pair, err := age.GenerateKeyPair()
	if err != nil {
		return nil, artifact.Digest{}, err
	}
	var epoch artifact.ID
	rand.Read(epoch[:])
	k := keys{Kind: keysKind, Version: wireVersion, Workspace: p.Workspace, Scope: p.Scope, Epoch: epoch, Recipient: pair.PublicKey, Parents: p.Parents, Author: author, Wraps: make([]wrap, 0, len(p.Readers))}
	key := wrappedKey{Kind: readerKind, Version: wireVersion, Workspace: p.Workspace, Scope: p.Scope, Epoch: epoch, Identity: pair.Identity.String()}
	total := 0
	for _, r := range p.Readers {
		w, err := key.forReader(r)
		if err != nil {
			return nil, artifact.Digest{}, err
		}
		total += len(w.File)
		if total > maxManagementBytes {
			return nil, artifact.Digest{}, artifact.ErrInvalid
		}
		k.Wraps = append(k.Wraps, w)
	}
	return signStatement(manager, &k)
}

func (k *wrappedKey) forReader(r Reader) (wrap, error) {
	body := *k
	body.Recipient = r.Device
	raw, err := artifact.EncodeFrame(&body)
	if err != nil {
		return wrap{}, err
	}
	defer clear(raw)
	wire, err := age.EncryptForPublicKeys(raw, []string{r.Recipient})
	return wrap{Device: r.Device, File: wire}, err
}

// Open validates the complete wrap list against the plan and opens just the
// requesting device's wrap using its hardware or software identity.
func (p *KeyPlan) Open(frame []byte, id artifact.Digest, manager signing.PublicKey, device artifact.Digest, identity agefile.Identity) (*Epoch, error) {
	k, err := p.verify(frame, id, manager)
	if err != nil {
		return nil, err
	}
	return k.open(id, device, identity)
}

func (k *keys) open(id artifact.Digest, device artifact.Digest, identity agefile.Identity) (*Epoch, error) {
	for _, w := range k.Wraps {
		if w.Device == device {
			return openWrapped(w.File, k.descriptor(id), device, identity)
		}
	}
	return nil, artifact.ErrInvalid
}

// Describe authenticates the public epoch parameters even for a device that
// joined later. That device can then validate an explicitly approved grant.
func (p *KeyPlan) Describe(frame []byte, id artifact.Digest, manager signing.PublicKey) (*Epoch, error) {
	k, err := p.verify(frame, id, manager)
	if err != nil {
		return nil, err
	}
	return k.descriptor(id), nil
}

func (k *keys) descriptor(id artifact.Digest) *Epoch {
	return &Epoch{Workspace: k.Workspace, Scope: k.Scope, Generation: k.Epoch, Keys: id, Recipient: k.Recipient}
}

func (p *KeyPlan) verify(frame []byte, id artifact.Digest, manager signing.PublicKey) (*keys, error) {
	var k keys
	if err := verifyStatement(frame, id, manager, &k); err != nil {
		return nil, err
	}
	return p.validateKeys(&k, manager)
}

func (p *KeyPlan) validateKeys(k *keys, manager signing.PublicKey) (*keys, error) {
	author, err := authorID(manager)
	if err != nil {
		return nil, err
	}
	if !p.valid(author) || k.Kind != keysKind || k.Version != wireVersion || k.Author != author || k.Workspace != p.Workspace || k.Scope != p.Scope || k.Parents == nil || !slices.Equal(k.Parents, p.Parents) || len(p.Readers) != len(k.Wraps) {
		return nil, artifact.ErrInvalid
	}
	if _, err := agefile.ParseHybridRecipient(k.Recipient); err != nil {
		return nil, artifact.ErrInvalid
	}
	for i, r := range p.Readers {
		if k.Wraps[i].Device != r.Device || len(k.Wraps[i].File) == 0 {
			return nil, artifact.ErrInvalid
		}
	}
	return k, nil
}

func openWrapped(file []byte, expected *Epoch, device artifact.Digest, identity agefile.Identity) (*Epoch, error) {
	if len(file) == 0 || identity == nil {
		return nil, artifact.ErrInvalid
	}
	raw, err := age.Decrypt(file, identity)
	if err != nil {
		return nil, err
	}
	defer clear(raw)
	var key wrappedKey
	if err := artifact.DecodeFrame(raw, &key); err != nil {
		return nil, err
	}
	if key.Kind != readerKind || key.Version != wireVersion || key.Workspace != expected.Workspace || key.Scope != expected.Scope || key.Epoch != expected.Generation || key.Recipient != device {
		return nil, artifact.ErrInvalid
	}
	secret, err := agefile.ParseHybridIdentity(key.Identity)
	if err != nil {
		return nil, artifact.ErrInvalid
	}
	if secret.Recipient().String() != expected.Recipient {
		return nil, artifact.ErrInvalid
	}
	result := *expected
	result.Identity = secret
	result.localWrap = bytes.Clone(file)
	return &result, nil
}
