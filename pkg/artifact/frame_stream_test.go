package artifact

import (
	"bytes"
	"errors"
	"fmt"
	"testing"
)

type canonicalProbe struct {
	_       struct{} `cbor:",toarray"`
	Payload []byte
}

func TestDecodeBoundedMatchesCanonicalBytes(t *testing.T) {
	t.Parallel()
	for _, size := range []int{0, 1, 512, 1 << 20, 6 << 20} {
		value := canonicalProbe{Payload: bytes.Repeat([]byte{0x5a}, size)}
		raw, err := EncodeBounded(&value, 32<<20)
		if err != nil {
			t.Fatal(err)
		}
		var got canonicalProbe
		if err := DecodeBounded(raw, &got, len(raw)); err != nil || !bytes.Equal(got.Payload, value.Payload) {
			t.Fatal(err)
		}
		if err := DecodeBounded(raw, &got, len(raw)-1); !errors.Is(err, ErrInvalid) {
			t.Fatal("limit", err)
		}
	}
	var number uint64
	if err := DecodeBounded([]byte{0x18, 0x00}, &number, 2); !errors.Is(err, ErrInvalid) {
		t.Fatal("non-minimal integer", err)
	}
	var blob []byte
	if err := DecodeBounded([]byte{0x58, 0x01, 0x42}, &blob, 3); !errors.Is(err, ErrInvalid) {
		t.Fatal("non-minimal length", err)
	}
	if err := DecodeBounded([]byte{0x41, 0x42, 0x00}, &blob, 3); !errors.Is(err, ErrInvalid) {
		t.Fatal("trailing bytes", err)
	}
}

func TestFrameMatchRejectsMismatchedOrExtraBytes(t *testing.T) {
	t.Parallel()
	m := frameMatch{remaining: []byte("abcd")}
	if n, err := m.Write([]byte("ab")); n != 2 || err != nil {
		t.Fatal(n, err)
	}
	if n, err := m.Write([]byte("ce")); n != 0 || !errors.Is(err, ErrInvalid) {
		t.Fatal(n, err)
	}
	if n, err := m.Write([]byte("cd")); n != 2 || err != nil || len(m.remaining) != 0 {
		t.Fatal(n, err)
	}
	if n, err := m.Write([]byte("e")); n != 0 || !errors.Is(err, ErrInvalid) {
		t.Fatal(n, err)
	}
}

func BenchmarkDecodeCanonicalLarge(b *testing.B) {
	for _, size := range []int{512, 1 << 20, 6 << 20} {
		b.Run(fmt.Sprint(size), func(b *testing.B) {
			probe := canonicalProbe{Payload: bytes.Repeat([]byte{0xa5}, size)}
			raw, err := EncodeBounded(&probe, 32<<20)
			if err != nil {
				b.Fatal(err)
			}
			b.ReportAllocs()
			b.SetBytes(int64(len(raw)))
			for b.Loop() {
				var got canonicalProbe
				if err := DecodeBounded(raw, &got, 32<<20); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}
