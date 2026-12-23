package signing

import (
	"crypto/sha512"
	"encoding/binary"
)

// verifiedKey is a digest of the algorithm, key, message and signature, each
// length-prefixed so no two inputs share an encoding. Stream the exact
// Message(domain, body) bytes instead of allocating a second large body just
// to hash it. The cache key has the original byte encoding.
func verifiedKey(pk PublicKey, domain string, body, sig []byte) [48]byte {
	h := sha512.New384()
	var n [8]byte
	part := func(b []byte) {
		binary.BigEndian.PutUint64(n[:], uint64(len(b)))
		h.Write(n[:])
		h.Write(b)
	}
	part([]byte(pk.Alg))
	part(pk.Bytes)
	binary.BigEndian.PutUint64(n[:], uint64(len(domain))+1+uint64(len(body)))
	h.Write(n[:])
	h.Write([]byte(domain))
	h.Write([]byte{0})
	h.Write(body)
	part(sig)
	var k [48]byte
	h.Sum(k[:0])
	return k
}
