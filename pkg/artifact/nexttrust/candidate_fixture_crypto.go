package nexttrust

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/hkdf"
	"crypto/sha256"
	"encoding/binary"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
)

// These are the normative next-protocol crypto checks, isolated from
// the current application and the authorization decisions.
// Never call these using raw user-provided keys as authorization.
func candidateScopeKey(secret []byte, workspace nextwire.WorkspaceID, scope nextwire.ScopeID, generation uint64) ([]byte, error) {
	if len(secret) != 32 {
		return nil, artifact.ErrInvalid
	}
	info := append([]byte("enbu.data-key.v1"), workspace[:]...)
	info = append(info, scope[:]...)
	info = binary.BigEndian.AppendUint64(info, generation)
	return hkdf.Key(sha256.New, secret, nil, string(info), 32)
}
func candidatePackAAD(pack *nextwire.Pack) ([]byte, error) {
	return artifact.EncodeBounded([]any{pack.Kind, pack.Version, pack.Workspace, pack.Scope, pack.Content}, 1024)
}
func candidateOpenPack(pack *nextwire.Pack, base []byte, maxPlainBytes int) ([]byte, error) {
	if len(base) != 32 || pack == nil || !pack.Content.Encrypted() || len(pack.Payload) < 28 {
		return nil, artifact.ErrInvalid
	}
	if len(pack.Payload)-28 > maxPlainBytes {
		return nil, nextwire.ErrPayloadBudget
	}
	aad, err := candidatePackAAD(pack)
	if err != nil {
		return nil, err
	}
	return candidateOpenSymmetric(base, pack.Payload, aad)
}

// Independent opener: conventional GCM takes the explicit 12-byte nonce
// prefix. The author separately generates a fresh nonce with crypto/rand.
func candidateOpenSymmetric(key, wire, aad []byte) ([]byte, error) {
	if len(key) != 32 || len(wire) < 28 {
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
	n := aead.NonceSize()
	return aead.Open(nil, wire[:n], wire[n:], aad)
}
func candidateOpenPageKey(scopeKey []byte, workspace nextwire.WorkspaceID, scope nextwire.ScopeID, generation uint64, page nextwire.ObjectID, wire []byte) ([]byte, error) {
	if len(scopeKey) != 32 || len(wire) != 32+28 {
		return nil, artifact.ErrInvalid
	}
	context := append([]byte{}, workspace[:]...)
	context = append(context, scope[:]...)
	context = binary.BigEndian.AppendUint64(context, generation)
	aad := append([]byte("enbu.roster.v1"), context...)
	aad = append(aad, page[:]...)
	out, err := candidateOpenSymmetric(scopeKey, wire, aad)
	if err != nil {
		return nil, err
	}
	if len(out) != 32 {
		clear(out)
		return nil, artifact.ErrInvalid
	}
	return out, nil
}
