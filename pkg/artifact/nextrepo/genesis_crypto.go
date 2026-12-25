package nextrepo

import (
	"crypto/hkdf"
	"crypto/sha256"
	"encoding/binary"

	"github.com/enbu-net/enbu/pkg/artifact/internal/nextcandidate"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
)

// These are the authoring complements of the nexttrust opener. Independent nexttrust verifies the actual output.
func (a *genesisAuthor) scopeKey(rootSecret []byte) ([]byte, error) {
	info := append([]byte("enbu.data-key.v1"), a.workspace[:]...)
	info = append(info, a.scope[:]...)
	info = binary.BigEndian.AppendUint64(info, 1)
	return hkdf.Key(sha256.New, rootSecret, nil, string(info), 32)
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
	aad := append([]byte("enbu.roster.v1"), a.workspace[:]...)
	aad = append(aad, a.scope[:]...)
	aad = binary.BigEndian.AppendUint64(aad, 1)
	aad = append(aad, id[:]...)
	return nextcandidate.Seal(scopeKey, pageKey, aad)
}
