package artifact

import (
	"context"
	"crypto/sha512"
	"encoding/hex"
	"strings"

	agefile "filippo.io/age"
	"github.com/enbu-net/enbu/pkg/age"
	"github.com/enbu-net/enbu/pkg/storage"
	"github.com/fxamacker/cbor/v2"
	"github.com/opencontainers/go-digest"
)

const artifactPrefix = "a2-"

// Epoch binds every encrypted object to the verified scope and Keys object.
// Readers and writers construct it only after validating their Control.
type Epoch struct {
	Generation ID
	Workspace  ID
	Scope      ID
	Keys       Digest
	Recipient  string
	Identity   agefile.Identity
}

type plaintext struct {
	_         struct{} `cbor:",toarray"`
	Workspace ID
	Scope     ID
	Keys      Digest
	Content   cbor.RawMessage
}
type encrypted struct {
	_    struct{} `cbor:",toarray"`
	Kind string
	File []byte
}

func address(id Digest) digest.Digest {
	return digest.NewDigestFromEncoded(storage.Algorithm, hex.EncodeToString(id[:]))
}

func (e *Epoch) put(ctx context.Context, s storage.Store, kind storage.Kind, content any) (Digest, error) {
	if err := ctx.Err(); err != nil {
		return Digest{}, err
	}
	wire, err := e.seal(kind, content)
	if err != nil {
		return Digest{}, err
	}
	id := sha512.Sum384(wire)
	return id, s.Publish(ctx, storage.Object{Kind: kind, Rev: address(id), Head: wire})
}

func (e *Epoch) seal(kind storage.Kind, content any) ([]byte, error) {
	limit := int(kind.HeadLimit())
	raw, err := encodeBounded(content, limit)
	if err != nil {
		return nil, err
	}
	defer clear(raw)
	data, err := encodeBounded(&plaintext{Workspace: e.Workspace, Scope: e.Scope, Keys: e.Keys, Content: raw}, limit)
	if err != nil {
		return nil, err
	}
	defer clear(data)
	cipher, err := age.EncryptForPublicKeys(data, []string{e.Recipient})
	if err != nil {
		return nil, err
	}
	return encodeBounded(&encrypted{Kind: strings.TrimPrefix(string(kind), artifactPrefix), File: cipher}, limit)
}

func (e *Epoch) get(ctx context.Context, s storage.Store, kind storage.Kind, id Digest, content any) error {
	if e.Identity == nil {
		return ErrInvalid
	}
	wire, err := s.FetchHead(ctx, kind, "", address(id))
	if err != nil {
		return err
	}
	limit := int(kind.HeadLimit())
	if len(wire) > limit || sha512.Sum384(wire) != id {
		return ErrInvalid
	}
	var sealed encrypted
	if err := decodeBounded(wire, &sealed, limit); err != nil {
		return err
	}
	if sealed.Kind != strings.TrimPrefix(string(kind), artifactPrefix) {
		return ErrInvalid
	}
	data, err := age.Decrypt(sealed.File, e.Identity)
	if err != nil {
		return err
	}
	defer clear(data)
	var body plaintext
	if err := decodeBounded(data, &body, limit); err != nil {
		return err
	}
	defer clear(body.Content)
	if body.Workspace != e.Workspace || body.Scope != e.Scope || body.Keys != e.Keys {
		return ErrInvalid
	}
	return decodeBounded(body.Content, content, limit)
}
