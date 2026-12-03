package storage

import (
	"bytes"
	"testing"
)

// A pack comes from untrusted storage: decoding never panics, and a head that
// decodes encodes back to the same bytes.
func FuzzDecodePackHead(f *testing.F) {
	f.Add(packHead{total: 2, count: 2}.encode())
	f.Add([]byte(packMagic))
	f.Add([]byte{})
	f.Fuzz(func(t *testing.T, b []byte) {
		h, err := decodePackHead(b)
		if err != nil {
			return
		}
		if got := h.encode(); !bytes.Equal(got, b) {
			t.Fatalf("decode(%x) re-encodes to %x", b, got)
		}
	})
}

func FuzzDecodePackPayload(f *testing.F) {
	f.Add(encodePackPayload([]packEntry{{kind: KindControl, head: []byte("x")}}), uint64(1))
	f.Add([]byte{}, uint64(0))
	f.Fuzz(func(t *testing.T, b []byte, count uint64) {
		entries, err := decodePackPayload(b, "", count)
		if err == nil && uint64(len(entries)) > count {
			t.Fatalf("%d entries, more than the %d the head names", len(entries), count)
		}
	})
}
