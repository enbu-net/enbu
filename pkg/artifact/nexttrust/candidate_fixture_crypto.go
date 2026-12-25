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

// candidateSealOverhead is what AES-256-GCM adds: a 12-byte nonce in
// front and a 16-byte tag at the end.
const candidateSealOverhead = 12 + 16

// Holding a key is not authorization: callers pass keys they derived from
// an authenticated tree, never raw caller input.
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
func candidateOpenPack(pack *nextwire.Pack, key []byte, maxPlainBytes int) ([]byte, error) {
	if pack == nil || len(pack.Payload) < candidateSealOverhead {
		return nil, artifact.ErrInvalid
	}
	if len(pack.Payload)-candidateSealOverhead > maxPlainBytes {
		return nil, nextwire.ErrPayloadBudget
	}
	aad, err := candidatePackAAD(pack)
	if err != nil {
		return nil, err
	}
	return candidateOpen(key, pack.Payload, aad)
}

// candidateOpen opens nonce || ciphertext || tag of AES-256-GCM.
func candidateOpen(key, wire, aad []byte) ([]byte, error) {
	if len(key) != 32 || len(wire) < candidateSealOverhead {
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
	return aead.Open(nil, nil, wire, aad)
}

// candidatePageKeyAAD binds a sealed page key to its place, as roster-ref
// in protocol.cddl defines it.
func candidatePageKeyAAD(workspace nextwire.WorkspaceID, scope nextwire.ScopeID, generation uint64, page nextwire.ObjectID) []byte {
	aad := append([]byte("enbu.roster.v1"), workspace[:]...)
	aad = append(aad, scope[:]...)
	aad = binary.BigEndian.AppendUint64(aad, generation)
	return append(aad, page[:]...)
}
func candidateOpenPageKey(scopeKey []byte, workspace nextwire.WorkspaceID, scope nextwire.ScopeID, generation uint64, page nextwire.ObjectID, wire []byte) ([]byte, error) {
	if len(wire) != 32+candidateSealOverhead {
		return nil, artifact.ErrInvalid
	}
	return candidateOpen(scopeKey, wire, candidatePageKeyAAD(workspace, scope, generation, page))
}
