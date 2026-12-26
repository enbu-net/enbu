package nextwire

import (
	"bytes"
	"testing"
)

// directHead is deliberately independent of the production CBOR library.
// These small fixtures only need lengths through 16 bits.
func directHead(major byte, n int) []byte {
	switch {
	case n < 24:
		return []byte{major<<5 | byte(n)}
	case n < 256:
		return []byte{major<<5 | 24, byte(n)}
	default:
		return []byte{major<<5 | 25, byte(n >> 8), byte(n)}
	}
}

func directBstr(b []byte) []byte { return append(directHead(2, len(b)), b...) }
func directText(s string) []byte { return append(directHead(3, len(s)), s...) }

func directArray(items ...[]byte) []byte {
	return append(directHead(4, len(items)), bytes.Join(items, nil)...)
}

func TestIndependentVectorConstruction(t *testing.T) {
	t.Parallel()
	workspace := directBstr(bytes.Repeat([]byte{0x11}, 16))
	scope := directBstr(bytes.Repeat([]byte{0x22}, 16))
	anchor := directArray(directBstr(bytes.Repeat([]byte{0x33}, 32)), directBstr(bytes.Repeat([]byte{0x44}, 32)))
	author := directBstr(bytes.Repeat([]byte{0x55}, 32))
	change := directBstr(bytes.Repeat([]byte{0x66}, 32))
	one := []byte{1}
	body := directArray(directText("enbu.commit"), one, workspace, scope, anchor, author, change)
	envelope := directArray(directBstr(body), directArray(directArray(author, directBstr([]byte{0xaa, 0x55}))))
	pack := directArray(directText("enbu.pack"), one, workspace, scope, directText("coverage"), directBstr([]byte{0, 1}))
	card := directCard(t, "ed25519")
	for name, generated := range map[string][]byte{
		"commit-body.cbor":     body,
		"commit-envelope.cbor": envelope,
		"pack.cbor":            pack,
		"device-card.cbor":     card,
	} {
		if !bytes.Equal(generated, fixture(t, name)) {
			t.Fatal("independent vector changed", name)
		}
	}
}

func directCard(t *testing.T, name string) []byte {
	t.Helper()
	key := fixture(t, "key-"+name+".bin")
	recipient := fixture(t, "recipient-"+name+".txt")
	pk := append([]byte{0xa2}, directText("alg")...)
	pk = append(pk, directText("mldsa87-"+name)...)
	pk = append(pk, directText("key")...)
	pk = append(pk, directBstr(key)...)
	return directArray(directText("enbu.device-card"), []byte{1}, pk, directText(string(recipient)))
}

// A former 48-byte protocol reference is never silently accepted or truncated.
// Test the actual decoders, not only the new typed constructors.
func TestRejectOldProtocolDigestWidths(t *testing.T) {
	t.Parallel()
	d := func(x byte, n int) []byte { return directBstr(bytes.Repeat([]byte{x}, n)) }
	for _, width := range []int{31, 33, 48} {
		ref := directArray(d(1, 32), d(2, 32))
		w := directArray(directText("enbu.commit"), []byte{1}, d(3, 16), d(4, 16), ref, d(5, width), d(6, 32))
		outer := directArray(directBstr(w), directArray(directArray(d(5, width), directBstr([]byte{7}))))
		if v, err := DecodeCommit(outer, limit); v != nil || err == nil {
			t.Fatal("old author width accepted", width, err)
		}
		w = directArray(directText("enbu.commit"), []byte{1}, d(3, 16), d(4, 16), directArray(d(1, width), d(2, 32)), d(5, 32), d(6, 32))
		if v, err := decodeCommitBody(w, limit); v != nil || err == nil {
			t.Fatal("old statement width accepted", width, err)
		}
		w = directArray(directText("enbu.commit"), []byte{1}, d(3, 16), d(4, 16), directArray(d(1, 32), d(2, width)), d(5, 32), d(6, 32))
		if v, err := decodeCommitBody(w, limit); v != nil || err == nil {
			t.Fatal("old object width accepted", width, err)
		}
		w = directArray(directText("enbu.commit"), []byte{1}, d(3, 16), d(4, 16), ref, d(5, 32), d(6, width))
		if v, err := decodeCommitBody(w, limit); v != nil || err == nil {
			t.Fatal("old pack width accepted", width, err)
		}
	}
}
