// Package nextcandidate contains the proposed authoring framing only.
// It confers no writer/reader authorization and is not the production
// encryption format. The independent nexttrust opener verifies its output.
package nextcandidate

import (
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha512"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
	"golang.org/x/crypto/chacha20poly1305"
)

func SealPack(workspace nextwire.WorkspaceID, scope nextwire.ScopeID, kind nextwire.ContentKind, base, plain []byte, maxPlain, maxWire int) ([]byte, nextwire.ObjectID, error) {
	if len(base) != 32 {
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
	info := append([]byte("enbu.pack.xchacha.v1"), aad...)
	key, err := hkdf.Key(sha512.New384, base, nil, string(info), 32)
	if err != nil {
		return nil, nextwire.ObjectID{}, err
	}
	defer clear(key)
	wire, err := SealX(key, plain, aad)
	if err != nil {
		return nil, nextwire.ObjectID{}, err
	}
	return nextwire.EncodePack(workspace, scope, kind, wire, maxWire)
}
func SealX(key, plain, aad []byte) ([]byte, error) {
	aead, err := chacha20poly1305.NewX(key)
	if err != nil {
		return nil, err
	}
	nonce := make([]byte, chacha20poly1305.NonceSizeX)
	if _, err = rand.Read(nonce); err != nil {
		return nil, err
	}
	return aead.Seal(nonce, nonce, plain, aad), nil
}
