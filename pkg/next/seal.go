package next

import (
	"crypto/aes"
	"crypto/cipher"

	"github.com/enbu-net/enbu/pkg/secretmem"
)

func crypt(key, body, aad []byte, encrypt bool) ([]byte, error) {
	if len(key) != 32 {
		return nil, ErrInvalid
	}
	return secretmem.Run(func() ([]byte, error) {
		block, err := aes.NewCipher(key)
		if err != nil {
			return nil, err
		}
		aead, err := cipher.NewGCMWithRandomNonce(block)
		if err != nil {
			return nil, err
		}
		if encrypt {
			return aead.Seal(nil, nil, body, aad), nil //nolint:gosec // NewGCMWithRandomNonce generates a fresh nonce and requires an empty caller nonce.
		}
		b, err := aead.Open(nil, nil, body, aad)
		if err != nil {
			return nil, ErrInvalid
		}
		return b, nil
	})
}

func associated(s Scope, kind string) []byte {
	return append([]byte("enbu.next."+kind+".1/"), s[:]...)
}
