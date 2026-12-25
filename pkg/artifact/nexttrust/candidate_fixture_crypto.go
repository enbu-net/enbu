package nexttrust

import (
	"crypto/hkdf"
	"crypto/sha512"
	"encoding/binary"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
	"golang.org/x/crypto/chacha20poly1305"
)

// This is the non-normative, isolated XChaCha candidate format from
// roster-aead-comparison.md, not an existing product encryption format.
// Never call these using raw user-provided keys as authorization.
func candidateScopeKey(secret []byte, workspace nextwire.WorkspaceID, scope nextwire.ScopeID, generation uint64) ([]byte, error) {
	if len(secret) != 32 {
		return nil, artifact.ErrInvalid
	}
	info := append([]byte("enbu.data-key.v1"), workspace[:]...)
	info = append(info, scope[:]...)
	info = binary.BigEndian.AppendUint64(info, generation)
	return hkdf.Key(sha512.New384, secret, nil, string(info), 32)
}
func candidatePackAAD(pack *nextwire.Pack) ([]byte, error) {
	return artifact.EncodeBounded([]any{pack.Kind, pack.Version, pack.Workspace, pack.Scope, pack.Content}, 1024)
}
func candidateOpenPack(pack *nextwire.Pack, base []byte, maxPlainBytes int) ([]byte, error) {
	if len(base) != 32 || pack == nil || len(pack.Payload) < chacha20poly1305.NonceSizeX+chacha20poly1305.Overhead {
		return nil, artifact.ErrInvalid
	}
	if len(pack.Payload)-chacha20poly1305.NonceSizeX-chacha20poly1305.Overhead > maxPlainBytes {
		return nil, nextwire.ErrPayloadBudget
	}
	aad, err := candidatePackAAD(pack)
	if err != nil {
		return nil, err
	}
	info := append([]byte("enbu.pack.xchacha.v1"), aad...)
	key, err := hkdf.Key(sha512.New384, base, nil, string(info), 32)
	if err != nil {
		return nil, err
	}
	defer clear(key)
	return candidateOpenX(key, pack.Payload, aad)
}
func candidateOpenX(key, wire, aad []byte) ([]byte, error) {
	if len(wire) < chacha20poly1305.NonceSizeX+chacha20poly1305.Overhead {
		return nil, artifact.ErrInvalid
	}
	aead, err := chacha20poly1305.NewX(key)
	if err != nil {
		return nil, err
	}
	return aead.Open(nil, wire[:chacha20poly1305.NonceSizeX], wire[chacha20poly1305.NonceSizeX:], aad)
}
func candidateOpenPageKey(scopeKey []byte, workspace nextwire.WorkspaceID, scope nextwire.ScopeID, generation uint64, page nextwire.ObjectID, wire []byte) ([]byte, error) {
	if len(scopeKey) != 32 || len(wire) != 32+chacha20poly1305.NonceSizeX+chacha20poly1305.Overhead {
		return nil, artifact.ErrInvalid
	}
	context := append([]byte{}, workspace[:]...)
	context = append(context, scope[:]...)
	context = binary.BigEndian.AppendUint64(context, generation)
	info := append([]byte("enbu.roster.wrap.xchacha.v1"), context...)
	key, err := hkdf.Key(sha512.New384, scopeKey, nil, string(info), 32)
	if err != nil {
		return nil, err
	}
	defer clear(key)
	aad := append([]byte("enbu.roster.v1"), context...)
	aad = append(aad, page[:]...)
	out, err := candidateOpenX(key, wire, aad)
	if err != nil {
		return nil, err
	}
	if len(out) != 32 {
		clear(out)
		return nil, artifact.ErrInvalid
	}
	return out, nil
}
