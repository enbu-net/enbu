// Package nextcandidate seals encrypted packs and roster page keys for the
// experimental authors. It confers no writer or reader authorization. The
// independent opener in nexttrust verifies its output.
package nextcandidate

import (
	"crypto/aes"
	"crypto/cipher"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
)

// SealPack encrypts plain under key (the scope data key, a page key or a
// version's DEK) and frames it as a Pack. The associated data is the Pack's
// own header, so a payload never moves to another scope or content kind.
func SealPack(workspace nextwire.WorkspaceID, scope nextwire.ScopeID, kind nextwire.ContentKind, key, plain []byte, maxPlain, maxWire int) ([]byte, nextwire.ObjectID, error) {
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
	sealed, err := Seal(key, plain, aad)
	if err != nil {
		return nil, nextwire.ObjectID{}, err
	}
	return nextwire.EncodePack(workspace, scope, kind, sealed, maxWire)
}

// Seal returns nonce || ciphertext || tag of AES-256-GCM with a random
// 12-byte nonce.
func Seal(key, plain, aad []byte) ([]byte, error) {
	if len(key) != 32 {
		return nil, artifact.ErrInvalid
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	aead, err := cipher.NewGCMWithRandomNonce(block)
	if err != nil {
		return nil, err
	}
	return aead.Seal(nil, nil, plain, aad), nil //nolint:gosec // NewGCMWithRandomNonce draws the nonce itself.
}
