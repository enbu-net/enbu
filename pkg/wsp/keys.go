package wsp

import (
	"context"
	"crypto/cipher"
	"crypto/sha256"
	"crypto/subtle"
	"errors"
	"fmt"
	"slices"

	"github.com/enbu-net/enbu/pkg/signing"
	"github.com/enbu-net/enbu/pkg/storage"
	"github.com/opencontainers/go-digest"
	"golang.org/x/crypto/chacha20poly1305"
)

// Keys is a signed key bundle of one resource. Every revision of the resource
// is encrypted with the key of the bundle its State names, instead of with age
// for every member, so letting another device read is wrapping one key for
// it, and stopping one is a new bundle the next revision uses.
//
// The key itself is in the payload: age-encrypted for each of the Readers on
// its own, so a reader decrypts one wrap rather than trying every one, and each
// key of the Parents sealed with it. A device that can open a bundle can open
// every bundle below it, so a device that may read now also reads the history
// (the reason a bundle names its parents at all).
//
// A bundle that Extends its only parent keeps the parent's key and wraps it
// only for the devices it adds: letting one more device read costs one wrap,
// not one for every reader, which for a team of a thousand would make every
// approval a megabyte per environment. Its readers are its own and those of
// the bundle it extends, and its payload chains nothing, since the key is the
// same. A removal needs a new key, so it is always a full bundle.
//
// A bundle carries the authority of its signature only: the author must be a
// principal of the Control it names. Storage cannot add a bundle, and a
// bundle cannot make a revision readable by anyone its author could not
// already give the content to.
type Keys struct {
	Workspace string             `cbor:"workspace"`
	Resource  string             `cbor:"resource"`
	Parents   []digest.Digest    `cbor:"parents"` // sorted, unique; the bundles whose keys Payload carries
	Control   digest.Digest      `cbor:"control"` // Control revision the author saw
	Readers   []signing.DeviceID `cbor:"readers"` // sorted, unique; the devices the key is wrapped for
	Payload   digest.Digest      `cbor:"payload"`
	// KeyCommit commits to the key (KeyCommitment), so every reader, and
	// every child that chains it, must arrive at the one key the author
	// signed for: a wrap or chain entry that yields another key is refused.
	KeyCommit []byte           `cbor:"key_commit"`
	Author    signing.DeviceID `cbor:"author"`
	// Extends names the only parent when this bundle adds readers to its key
	// (KeyCommit is then the parent's); Readers lists only the added devices.
	Extends digest.Digest `cbor:"extends,omitempty"`
}

// KeysPayload is the stored payload of a bundle.
type KeysPayload struct {
	// Wrapped holds the key age-encrypted for each reader on its own, in the
	// order of the bundle's Readers: an age file with one stanza per reader
	// would make every reader try every stanza.
	Wrapped [][]byte `cbor:"wrapped"`
	// Chain holds the key of every parent, sealed with this bundle's key.
	Chain []ChainedKey `cbor:"chain"`
}

// WrappedFor returns the wrap of k's key for device, if k lists it as a reader.
func (p *KeysPayload) WrappedFor(k *VerifiedKeys, device signing.DeviceID) ([]byte, bool) {
	i, ok := slices.BinarySearch(k.Readers, device)
	if !ok || i >= len(p.Wrapped) {
		return nil, false
	}
	return p.Wrapped[i], true
}

// ChainedKey is the key of a parent bundle sealed with the child's key.
type ChainedKey struct {
	Parent digest.Digest `cbor:"parent"`
	Sealed []byte        `cbor:"sealed"`
}

// VerifiedKeys is a bundle whose signature was checked against the Control it names.
type VerifiedKeys struct {
	Keys
	Digest digest.Digest
}

// KeySize is the size of a resource key.
const KeySize = chacha20poly1305.KeySize

// Scope is the storage listing bucket of the bundle, the scope of its resource.
func (k Keys) Scope() string { return storage.StateScope(k.Workspace, k.Resource) }

// KeyCommitment is what a bundle signs about its key. The key is random and
// 256 bits, so its hash reveals nothing about it.
func KeyCommitment(key []byte) []byte {
	sum := sha256.Sum256(append([]byte("enbu.key-commit.v1\x00"), key...))
	return sum[:]
}

// Opens reports whether key is the key this bundle signed for.
func (k Keys) Opens(key []byte) bool {
	return len(key) == KeySize && subtle.ConstantTimeCompare(KeyCommitment(key), k.KeyCommit) == 1
}

// Reads reports whether the key is wrapped for device in this bundle. A
// device may also read a bundle that extends one wrapped for it.
func (k Keys) Reads(device signing.DeviceID) bool {
	_, ok := slices.BinarySearch(k.Readers, device)
	return ok
}

func (k Keys) validate() error {
	if k.Workspace == "" || k.Resource == "" {
		return invalid("keys have no workspace or resource")
	}
	if len(k.Parents) > MaxParents {
		return invalid("keys have too many parents")
	}
	for i, p := range k.Parents {
		if err := validDigest(p); err != nil {
			return invalid("keys parent: %v", err)
		}
		if i > 0 && k.Parents[i-1] >= p {
			return invalid("keys parents must be sorted and unique")
		}
	}
	if len(k.Readers) == 0 || len(k.Readers) > MaxPrincipals {
		return invalid("keys must have 1..%d readers", MaxPrincipals)
	}
	for i, r := range k.Readers {
		if err := r.Validate(); err != nil {
			return invalid("keys reader: %v", err)
		}
		if i > 0 && k.Readers[i-1] >= r {
			return invalid("keys readers must be sorted and unique")
		}
	}
	if err := validDigest(k.Control); err != nil {
		return invalid("keys control: %v", err)
	}
	if err := validDigest(k.Payload); err != nil {
		return invalid("keys payload: %v", err)
	}
	if len(k.KeyCommit) != sha256.Size {
		return invalid("keys have no key commitment")
	}
	if err := k.Author.Validate(); err != nil {
		return invalid("keys author: %v", err)
	}
	if k.Extends != "" {
		// The author already reads the key it extends, so it need not be
		// among the devices it adds.
		if len(k.Parents) != 1 || k.Parents[0] != k.Extends {
			return invalid("keys extend a bundle that is not their only parent")
		}
		return nil
	}
	if !k.Reads(k.Author) {
		return invalid("keys author is not a reader")
	}
	return nil
}

// EncodeKeysPayload returns the stored payload. Chain must name every parent once.
func EncodeKeysPayload(p KeysPayload) ([]byte, error) {
	p.Chain = slices.Clone(p.Chain)
	slices.SortFunc(p.Chain, func(a, b ChainedKey) int { return compareDigests(a.Parent, b.Parent) })
	return encMode.Marshal(p)
}

func compareDigests(a, b digest.Digest) int {
	switch {
	case a < b:
		return -1
	case a > b:
		return 1
	}
	return 0
}

// SignKeys signs k, whose Author must be signer, and returns the stored head.
func SignKeys(k Keys, signer signing.Signer) ([]byte, error) {
	k.Parents = slices.Clone(k.Parents)
	sortDigests(k.Parents)
	k.Readers = slices.Clone(k.Readers)
	slices.Sort(k.Readers)
	if err := k.validate(); err != nil {
		return nil, err
	}
	if signer.Public().DeviceID() != k.Author {
		return nil, invalid("signer is not the keys author")
	}
	body, err := encMode.Marshal(k)
	if err != nil {
		return nil, err
	}
	sig, err := signer.Sign(signing.DomainKeys, body)
	if err != nil {
		return nil, err
	}
	return Signed{Body: body, Signature: sig}.Encode()
}

// VerifyKeys checks one stored bundle of workspace and resource against the
// Control it names, the way VerifyRevision checks a State.
func VerifyKeys(view *ControlView, workspace, resource string, rev digest.Digest, blob []byte) (*VerifiedKeys, error) {
	if digest.FromBytes(blob) != rev {
		return nil, invalid("keys do not match their revision %s", rev)
	}
	signed, err := DecodeSigned(blob)
	if err != nil {
		return nil, err
	}
	var k Keys
	if err := decodeCanonical(signed.Body, &k); err != nil {
		return nil, err
	}
	if err := k.validate(); err != nil {
		return nil, err
	}
	if k.Workspace != workspace || k.Resource != resource {
		return nil, invalid("keys are for %s/%s, not %s/%s", k.Workspace, k.Resource, workspace, resource)
	}
	written, ok := view.Get(k.Control)
	if !ok {
		return nil, fmt.Errorf("%w: %s", ErrUnknownStateControl, k.Control)
	}
	author, ok := written.Principal(k.Author)
	if !ok {
		return nil, invalid("keys author %s is not a principal of the control it names", k.Author)
	}
	if err := signing.Verify(author.Signing, signing.DomainKeys, signed.Body, signed.Signature); err != nil {
		return nil, invalid("keys signature: %v", err)
	}
	return &VerifiedKeys{Keys: k, Digest: rev}, nil
}

// KeysResource reads the workspace and resource a stored bundle names,
// without verifying anything, like StateResource.
func KeysResource(blob []byte) (workspace, resource string, err error) {
	signed, err := DecodeSigned(blob)
	if err != nil {
		return "", "", err
	}
	var k Keys
	if err := decodeCanonical(signed.Body, &k); err != nil {
		return "", "", err
	}
	if err := k.validate(); err != nil {
		return "", "", err
	}
	return k.Workspace, k.Resource, nil
}

// KeysAuthorIsCurrent reports whether a bundle may be used for new revisions:
// its author must still be a member, without a removal since the Control it
// names. A removed member can still sign a bundle naming an old Control, and
// nobody can tell from the outside whom its key was really wrapped for.
func KeysAuthorIsCurrent(view *ControlView, head *Verified, k *VerifiedKeys) bool {
	if _, ok := head.Principal(k.Author); !ok {
		return false
	}
	return view.MembershipUnbroken(head.Digest, k.Control, k.Author)
}

// FetchKeys fetches and verifies one bundle by name.
func FetchKeys(ctx context.Context, store storage.Store, view *ControlView, workspace, resource string, rev digest.Digest) (*VerifiedKeys, error) {
	blob, err := store.FetchHead(ctx, storage.KindKeys, storage.StateScope(workspace, resource), rev)
	if err != nil {
		return nil, err
	}
	return VerifyKeys(view, workspace, resource, rev, blob)
}

// maxKeys bounds how many bundles of one resource a load reads.
var maxKeys = 4096

// LoadKeys reads and verifies every bundle of a resource that storage lists.
// Damaged and unauthorized bundles are left out; they carry no authority.
func LoadKeys(ctx context.Context, store storage.Store, view *ControlView, workspace, resource string) (map[digest.Digest]*VerifiedKeys, error) {
	revs, err := store.Discover(ctx, storage.KindKeys, storage.StateScope(workspace, resource))
	if err != nil {
		return nil, err
	}
	if len(revs) > maxKeys {
		return nil, invalid("resource has too many key bundles")
	}
	out := map[digest.Digest]*VerifiedKeys{}
	scope := storage.StateScope(workspace, resource)
	heads := newHeadBatches(store, storage.KindKeys, scope, revs)
	for _, rev := range revs {
		blob, err := heads.fetch(ctx, rev, len(revs), nil)
		var k *VerifiedKeys
		if err == nil {
			// A bundle this process verified is not checked again; its
			// Control must still be in this view.
			if c := cachedKeys(rev); c != nil && c.Workspace == workspace && c.Resource == resource {
				if _, ok := view.Get(c.Control); ok {
					k = c
				}
			}
			if k == nil {
				if k, err = VerifyKeys(view, workspace, resource, rev, blob); err == nil {
					rememberKeys(k)
				}
			}
		}
		switch {
		case errors.Is(err, storage.ErrNotFound), errors.Is(err, storage.ErrCorrupt), errors.Is(err, ErrInvalid), errors.Is(err, ErrUnknownStateControl):
			continue
		case err != nil:
			return nil, err
		}
		out[rev] = k
	}
	return out, nil
}

// KeyHeads returns the bundles no other bundle among all names as a parent,
// sorted by digest.
func KeyHeads(all map[digest.Digest]*VerifiedKeys) []*VerifiedKeys {
	below := map[digest.Digest]bool{}
	for _, k := range all {
		for _, p := range k.Parents {
			below[p] = true
		}
	}
	var out []*VerifiedKeys
	for d, k := range all {
		if !below[d] {
			out = append(out, k)
		}
	}
	slices.SortFunc(out, func(a, b *VerifiedKeys) int { return compareDigests(a.Digest, b.Digest) })
	return out
}

// MaxKeysPayloadBytes bounds a bundle's payload.
const MaxKeysPayloadBytes = storage.MaxPayloadBytes

// ReadKeysPayload reads the payload of a verified bundle and checks it is the
// one the bundle names.
func ReadKeysPayload(ctx context.Context, store storage.Store, k *VerifiedKeys) (*KeysPayload, error) {
	data, err := storage.ReadPayload(ctx, store, storage.KindKeys, k.Scope(), k.Digest, MaxKeysPayloadBytes)
	if err != nil {
		return nil, err
	}
	if digest.FromBytes(data) != k.Payload {
		return nil, fmt.Errorf("%w: key payload does not match the signed bundle", storage.ErrCorrupt)
	}
	var p KeysPayload
	if err := decodeCanonical(data, &p); err != nil {
		return nil, err
	}
	if len(p.Wrapped) != len(k.Readers) {
		return nil, invalid("key payload does not wrap the key for every reader")
	}
	if k.Extends != "" {
		if len(p.Chain) != 0 {
			return nil, invalid("key payload of an extension chains a key")
		}
		return &p, nil
	}
	if len(p.Chain) != len(k.Parents) {
		return nil, invalid("key payload does not carry every parent key")
	}
	for i, c := range p.Chain {
		if c.Parent != k.Parents[i] {
			return nil, invalid("key payload does not carry every parent key")
		}
	}
	return &p, nil
}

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
