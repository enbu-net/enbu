package nextrepo

import (
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha512"
	"encoding/binary"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
	"golang.org/x/crypto/chacha20poly1305"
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
	if len(plain) > a.budget.Payload.MaxBytes {
		return nil, nextwire.ObjectID{}, nextwire.ErrPayloadBudget
	}
	// Obtain the exact canonical header through the existing pack codec;
	// avoid a second hand-maintained pack kind/version constant.
	header, _, err := nextwire.EncodePack(a.workspace, a.scope, kind, []byte{}, a.budget.PackBytes)
	if err != nil {
		return nil, nextwire.ObjectID{}, err
	}
	p, _, err := nextwire.DecodePack(header, a.budget.PackBytes)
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
	wire, err := sealCandidateX(key, plain, aad)
	if err != nil {
		return nil, nextwire.ObjectID{}, err
	}
	return nextwire.EncodePack(a.workspace, a.scope, kind, wire, a.budget.PackBytes)
}
func sealCandidateX(key, plain, aad []byte) ([]byte, error) {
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
	return sealCandidateX(key, pageKey, aad)
}
