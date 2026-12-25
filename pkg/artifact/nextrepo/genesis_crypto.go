package nextrepo

import (
	"crypto/hkdf"
	"crypto/sha512"
	"encoding/binary"

	"github.com/enbu-net/enbu/pkg/artifact/internal/nextcandidate"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
)

// These are authoring complements of the non-normative candidate
// format only. Independent nexttrust verifies the actual output.
func (a *genesisAuthor) scopeKey(rootSecret []byte) ([]byte, error) {
	info := append([]byte("enbu.data-key.v1"), a.workspace[:]...)
	info = append(info, a.scope[:]...)
	info = binary.BigEndian.AppendUint64(info, 1)
	return hkdf.Key(sha512.New384, rootSecret, nil, string(info), 32)
}
func (a *genesisAuthor) pack(kind nextwire.ContentKind, payload []byte) ([]byte, nextwire.ObjectID, error) {
	if len(payload) > a.budget.Payload.MaxBytes {
		return nil, nextwire.ObjectID{}, nextwire.ErrPayloadBudget
	}
	return nextwire.EncodePack(a.workspace, a.scope, kind, payload, a.budget.PackBytes)
}
func (a *genesisAuthor) sealedPack(kind nextwire.ContentKind, base, plain []byte) ([]byte, nextwire.ObjectID, error) {
	return nextcandidate.SealPack(a.workspace, a.scope, kind, base, plain, a.budget.Payload.MaxBytes, a.budget.PackBytes)
}
func (a *genesisAuthor) wrapPage(scopeKey, pageKey []byte, id nextwire.ObjectID) ([]byte, error) {
	context := append([]byte{}, a.workspace[:]...)
	context = append(context, a.scope[:]...)
	context = binary.BigEndian.AppendUint64(context, 1)
	info := append([]byte("enbu.roster.wrap.xchacha.v1"), context...)
	key, err := hkdf.Key(sha512.New384, scopeKey, nil, string(info), 32)
	if err != nil {
		return nil, err
	}
	defer clear(key)
	aad := append([]byte("enbu.roster.v1"), context...)
	aad = append(aad, id[:]...)
	return nextcandidate.SealX(key, pageKey, aad)
}
