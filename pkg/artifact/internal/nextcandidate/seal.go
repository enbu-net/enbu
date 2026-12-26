// Package nextcandidate contains the next-protocol authoring framing only.
// It confers no writer/reader authorization and is not registered in the current product. The independent nexttrust opener verifies its output.
package nextcandidate

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
)

func SealPack(workspace nextwire.WorkspaceID, scope nextwire.ScopeID, kind nextwire.ContentKind, base, plain []byte, maxPlain, maxWire int) ([]byte, nextwire.ObjectID, error) {
	if len(base) != 32 || !kind.Encrypted() {
		return nil, nextwire.ObjectID{}, artifact.ErrInvalid
	}
	if maxPlain <= 0 || maxWire <= 0 || len(plain) > maxPlain {
		return nil, nextwire.ObjectID{}, nextwire.ErrPayloadBudget
	}
	header, _, err := nextwire.EncodePack(workspace, scope, kind, []byte{}, maxWire)
	if err != nil {
		return nil, nextwire.ObjectID{}, err
	}
	p, _, err := nextwire.DecodePack(header, maxWire)
	if err != nil {
		return nil, nextwire.ObjectID{}, err
	}
	aad, err := artifact.EncodeBounded([]any{p.Kind, p.Version, p.Workspace, p.Scope, p.Content}, 1024)
	if err != nil {
		return nil, nextwire.ObjectID{}, err
	}
	wire, err := SealSymmetric(base, plain, aad)
	if err != nil {
		return nil, nextwire.ObjectID{}, err
	}
	return nextwire.EncodePack(workspace, scope, kind, wire, maxWire)
}

// SealSymmetric emits the normative nonce[12] || ciphertext || tag[16].
// Key provenance and role authorization remain the caller's responsibility.
func SealSymmetric(key, plain, aad []byte) ([]byte, error) {
	if len(key) != 32 {
		return nil, artifact.ErrInvalid
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	nonce := make([]byte, aead.NonceSize())
	if _, err = rand.Read(nonce); err != nil {
		return nil, err
	}
	return aead.Seal(nonce, nonce, plain, aad), nil
}
