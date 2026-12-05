package storage

import (
	"bytes"
	"crypto/sha512"
	"testing"

	"github.com/opencontainers/go-digest"
)

func TestPackEncodingIsStrict(t *testing.T) {
	t.Parallel()
	h := packHead{total: 3, count: 1, base: digest.SHA384.FromString("base"), payload: sha512.Sum384([]byte("p"))}
	got, err := decodePackHead(h.encode())
	if err != nil || got != h {
		t.Fatalf("round trip: %+v %v", got, err)
	}
	for name, b := range map[string][]byte{
		"trailing":     append(h.encode(), 0),
		"short":        h.encode()[:10],
		"magic":        append([]byte("EPK2"), h.encode()[4:]...),
		"zero count":   packHead{total: 1, payload: h.payload}.encode(),
		"base, total":  packHead{total: 1, count: 1, base: h.base, payload: h.payload}.encode(),
		"total, count": packHead{total: 2, count: 1, payload: h.payload}.encode(),
	} {
		if _, err := decodePackHead(b); err == nil {
			t.Errorf("%s: decoded", name)
		}
	}
	entries := []PackEntry{{Kind: KindKeys, Head: []byte("k")}, {Kind: KindState, Head: []byte("s")}}
	payload := encodePackPayload(entries)
	if got, err := decodePackPayload(payload, "0123456789abcdef0123456789abcdef", 2); err != nil || len(got) != 2 || !bytes.Equal(got[1].Head, []byte("s")) {
		t.Fatalf("payload: %+v %v", got, err)
	}
	if _, err := decodePackPayload(payload, "", 2); err == nil {
		t.Fatal("a pack of the workspace-wide objects held a key bundle")
	}
	if _, err := decodePackPayload(payload[:len(payload)-1], "0123456789abcdef0123456789abcdef", 2); err == nil {
		t.Fatal("a cut payload decoded")
	}
}
