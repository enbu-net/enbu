package artifact

import (
	"bytes"
	"crypto/rand"
	"slices"

	agefile "filippo.io/age"
	"github.com/enbu-net/enbu/pkg/age"
	"github.com/enbu-net/enbu/pkg/signing"
)

const keysKind = "enbu.keys"
const readerKind = "enbu.reader"

// Reader binds a verified Control principal to its device's age recipient.
type Reader struct {
	Device    Digest
	Recipient string
}

// KeyPlan is derived from the verified Control transition. Parents and readers
// are unique and sorted by ID. Genesis uses an empty parent array.
type KeyPlan struct {
	Workspace ID
	Scope     ID
	Parents   []Digest
	Readers   []Reader
}

type wrap struct {
	_      struct{} `cbor:",toarray"`
	Device Digest
	File   []byte
}
type keys struct {
	_         struct{} `cbor:",toarray"`
	Kind      string
	Version   uint64
	Workspace ID
	Scope     ID
	Epoch     ID
	Recipient string
	Parents   []Digest
	Author    Digest
	Wraps     []wrap
}
type wrappedKey struct {
	_         struct{} `cbor:",toarray"`
	Kind      string
	Version   uint64
	Workspace ID
	Scope     ID
	Epoch     ID
	Recipient Digest
	Identity  string
}

func (p *KeyPlan) valid(author Digest) bool {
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
func (p *KeyPlan) Rotate(manager signing.Signer) ([]byte, Digest, error) {
	author, err := authorID(manager.Public())
	if err != nil {
		return nil, Digest{}, err
	}
	if !p.valid(author) {
		return nil, Digest{}, ErrInvalid
	}
	pair, err := age.GenerateKeyPair()
	if err != nil {
		return nil, Digest{}, err
	}
	var epoch ID
	rand.Read(epoch[:])
	k := keys{Kind: keysKind, Version: 2, Workspace: p.Workspace, Scope: p.Scope, Epoch: epoch, Recipient: pair.PublicKey, Parents: p.Parents, Author: author, Wraps: make([]wrap, 0, len(p.Readers))}
	key := wrappedKey{Kind: readerKind, Version: 2, Workspace: p.Workspace, Scope: p.Scope, Epoch: epoch, Identity: pair.Identity.String()}
	total := 0
	for _, r := range p.Readers {
		w, err := key.forReader(r)
		if err != nil {
			return nil, Digest{}, err
		}
		total += len(w.File)
		if total > maxFrameBytes {
			return nil, Digest{}, ErrInvalid
		}
		k.Wraps = append(k.Wraps, w)
	}
	return signStatement(manager, &k)
}

func (k *wrappedKey) forReader(r Reader) (wrap, error) {
	body := *k
	body.Recipient = r.Device
	raw, err := encodeFrame(&body)
	if err != nil {
		return wrap{}, err
	}
	defer clear(raw)
	wire, err := age.EncryptForPublicKeys(raw, []string{r.Recipient})
	return wrap{Device: r.Device, File: wire}, err
}

// Open validates the complete wrap list against the plan and opens just the
// requesting device's wrap using its hardware or software identity.
func (p *KeyPlan) Open(frame []byte, id Digest, manager signing.PublicKey, device Digest, identity agefile.Identity) (*Epoch, error) {
	k, err := p.verify(frame, id, manager)
	if err != nil {
		return nil, err
	}
	for _, w := range k.Wraps {
		if w.Device == device {
			return openWrapped(w.File, k.descriptor(id), device, identity)
		}
	}
	return nil, ErrInvalid
}

// Describe authenticates the public epoch parameters even for a device that
// joined later. That device can then validate an explicitly approved grant.
func (p *KeyPlan) Describe(frame []byte, id Digest, manager signing.PublicKey) (*Epoch, error) {
	k, err := p.verify(frame, id, manager)
	if err != nil {
		return nil, err
	}
	return k.descriptor(id), nil
}

func (k *keys) descriptor(id Digest) *Epoch {
	return &Epoch{Workspace: k.Workspace, Scope: k.Scope, Generation: k.Epoch, Keys: id, Recipient: k.Recipient}
}

func (p *KeyPlan) verify(frame []byte, id Digest, manager signing.PublicKey) (*keys, error) {
	var k keys
	if err := verifyStatement(frame, id, manager, &k); err != nil {
		return nil, err
	}
	author, err := authorID(manager)
	if err != nil {
		return nil, err
	}
	if !p.valid(author) || k.Kind != keysKind || k.Version != 2 || k.Author != author || k.Workspace != p.Workspace || k.Scope != p.Scope || k.Parents == nil || !slices.Equal(k.Parents, p.Parents) || len(p.Readers) != len(k.Wraps) {
		return nil, ErrInvalid
	}
	if _, err := agefile.ParseHybridRecipient(k.Recipient); err != nil {
		return nil, ErrInvalid
	}
	for i, r := range p.Readers {
		if k.Wraps[i].Device != r.Device || len(k.Wraps[i].File) == 0 {
			return nil, ErrInvalid
		}
	}
	return &k, nil
}

func openWrapped(file []byte, expected *Epoch, device Digest, identity agefile.Identity) (*Epoch, error) {
	if len(file) == 0 || identity == nil {
		return nil, ErrInvalid
	}
	raw, err := age.Decrypt(file, identity)
	if err != nil {
		return nil, err
	}
	defer clear(raw)
	var key wrappedKey
	if err := decodeFrame(raw, &key); err != nil {
		return nil, err
	}
	if key.Kind != readerKind || key.Version != 2 || key.Workspace != expected.Workspace || key.Scope != expected.Scope || key.Epoch != expected.Generation || key.Recipient != device {
		return nil, ErrInvalid
	}
	secret, err := agefile.ParseHybridIdentity(key.Identity)
	if err != nil {
		return nil, ErrInvalid
	}
	if secret.Recipient().String() != expected.Recipient {
		return nil, ErrInvalid
	}
	result := *expected
	result.Identity = secret
	return &result, nil
}
