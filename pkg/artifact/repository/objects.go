package repository

import (
	"context"
	"crypto/sha512"
	"encoding/hex"
	"fmt"
	"strings"

	agefile "filippo.io/age"
	"github.com/enbu-net/enbu/pkg/age"
	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/storage"
	"github.com/fxamacker/cbor/v2"
	"github.com/opencontainers/go-digest"
)

// Epoch binds every encrypted object to the verified scope and Keys object.
// Readers and writers construct it only after validating their Control.
type Epoch struct {
	Generation artifact.ID
	Workspace  artifact.ID
	Scope      artifact.ID
	Keys       artifact.Digest
	Recipient  string
	Identity   agefile.Identity
	localWrap  []byte
}

type plaintext struct {
	_         struct{} `cbor:",toarray"`
	Workspace artifact.ID
	Scope     artifact.ID
	Keys      artifact.Digest
	Content   cbor.RawMessage
}
type encrypted struct {
	_    struct{} `cbor:",toarray"`
	Kind string
	File []byte
}

func address(id artifact.Digest) digest.Digest {
	return digest.NewDigestFromEncoded(storage.Algorithm, hex.EncodeToString(id[:]))
}

func (e *Epoch) put(ctx context.Context, s storage.Store, kind storage.Kind, content any) (artifact.Digest, error) {
	if err := ctx.Err(); err != nil {
		return artifact.Digest{}, err
	}
	wire, err := e.seal(kind, content)
	if err != nil {
		return artifact.Digest{}, err
	}
	id := sha512.Sum384(wire)
	return id, s.Publish(ctx, storage.Object{Kind: kind, Rev: address(id), Head: wire})
}

func (e *Epoch) seal(kind storage.Kind, content any) ([]byte, error) {
	limit := int(kind.HeadLimit())
	raw, err := artifact.EncodeBounded(content, limit)
	if err != nil {
		return nil, err
	}
	defer clear(raw)
	data, err := artifact.EncodeBounded(&plaintext{Workspace: e.Workspace, Scope: e.Scope, Keys: e.Keys, Content: raw}, limit)
	if err != nil {
		return nil, err
	}
	defer clear(data)
	cipher, err := age.EncryptForPublicKeys(data, []string{e.Recipient})
	if err != nil {
		return nil, err
	}
	return artifact.EncodeBounded(&encrypted{Kind: strings.TrimPrefix(string(kind), storage.ArtifactPrefix), File: cipher}, limit)
}

func (e *Epoch) get(ctx context.Context, s storage.Store, kind storage.Kind, id artifact.Digest, content any) error {
	if e.Identity == nil {
		return artifact.ErrInvalid
	}
	wire, err := s.FetchHead(ctx, kind, address(id))
	if err != nil {
		return err
	}
	return e.openWire(kind, id, wire, content)
}

// openWire verifies the address, canonical frame and epoch binding before
// exposing a plaintext object. A prefetch can retrieve ciphertext only;
// identity use and decoding remain on the caller's sequential path.
func (e *Epoch) openWire(kind storage.Kind, id artifact.Digest, wire []byte, content any) error {
	if e.Identity == nil {
		return artifact.ErrInvalid
	}
	limit := int(kind.HeadLimit())
	if len(wire) > limit || sha512.Sum384(wire) != id {
		return artifact.ErrInvalid
	}
	var sealed encrypted
	if err := artifact.DecodeBounded(wire, &sealed, limit); err != nil {
		return err
	}
	if sealed.Kind != strings.TrimPrefix(string(kind), storage.ArtifactPrefix) {
		return artifact.ErrInvalid
	}
	// Only classify failures of the already fetched, digest-checked bytes.
	// The epoch identity was opened locally and matched to its recipient;
	// storage errors and failures opening that identity remain distinct.
	data, err := age.Decrypt(sealed.File, e.Identity)
	if err != nil {
		return fmt.Errorf("%w: %w", artifact.ErrInvalid, err)
	}
	defer clear(data)
	var body plaintext
	if err := artifact.DecodeBounded(data, &body, limit); err != nil {
		return err
	}
	defer clear(body.Content)
	if body.Workspace != e.Workspace || body.Scope != e.Scope || body.Keys != e.Keys {
		return artifact.ErrInvalid
	}
	return artifact.DecodeBounded(body.Content, content, limit)
}
